// Package vault gerencia a montagem do cofre (rclone crypt) e dos
// provedores de armazenamento pelo próprio painel do MinhaNuvem.
//
// Modelo de segurança:
//   - A senha do cofre nunca é gravada em disco nem logada. Dela deriva
//     (Argon2id) a chave que cifra as credenciais dos provedores guardadas
//     no arquivo de estado; sem a senha, o disco só tem ciphertext.
//   - A config do rclone (que contém as credenciais em uso) só existe em
//     tmpfs (RunDir), 0600, e é apagada ao trancar.
//   - Trancado = só ciphertext no provedor, mesmo com acesso à VPS.
//   - A criptografia dos arquivos (rclone crypt) usa a mesma senha do
//     cofre em todos os provedores cifrados.
package vault

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/crypto/argon2"
)

var (
	ErrWrongPassword = errors.New("senha do cofre incorreta")
	ErrLocked        = errors.New("cofre trancado")
	// ErrKeyRequired: montagem adotada após restart, sem a senha/chave em
	// memória. A UI pede a senha do cofre e repete a ação (HTTP 428).
	ErrKeyRequired = errors.New("digite a senha do cofre pra continuar")
	ErrNotFound    = errors.New("provedor não encontrado")
	ErrPrimary     = errors.New("o provedor principal não pode ser removido")
)

const verifierPlain = "minhanuvem-vault-ok"

// Provider é um provedor de armazenamento conectado.
type Provider struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Slug    string            `json:"slug"`
	Type    string            `json:"type"` // s3 | sftp | webdav | local | storagebox
	Primary bool              `json:"primary"`
	Enabled bool              `json:"enabled"`
	Crypt   bool              `json:"crypt"`
	Fields  map[string]string `json:"-"` // decifrados, só em memória
	// CredsEnc é o JSON de Fields cifrado com a chave derivada da senha.
	CredsEnc string `json:"credsEnc,omitempty"`
	// Bootstrap indica config base herdada (Storage Box) ainda não cifrada
	// com a senha do cofre; some no primeiro desbloqueio com senha.
	Bootstrap bool `json:"bootstrap,omitempty"`
	// Temporary: conexão de origem criada inline numa importação; é
	// descartada ao fim do job, salvo se o usuário mandar salvar.
	Temporary bool `json:"temporary,omitempty"`
}

// Path é o caminho do provedor dentro do drive ("/" pro principal).
func (p *Provider) Path() string {
	if p.Primary {
		return "/"
	}
	return "/" + p.Slug
}

type state struct {
	Salt            string      `json:"salt,omitempty"`
	Verifier        string      `json:"verifier,omitempty"`
	AutoLockMinutes int         `json:"autoLockMinutes"`
	Providers       []*Provider `json:"providers"`
}

type Event struct {
	At  int64  `json:"at"`
	Msg string `json:"msg"`
}

type ProviderStatus struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Slug      string `json:"slug"`
	Type      string `json:"type"`
	Primary   bool   `json:"primary"`
	Enabled   bool   `json:"enabled"`
	Crypt     bool   `json:"crypt"`
	Mounted   bool   `json:"mounted"`
	Path      string `json:"path"`
	Temporary bool   `json:"temporary,omitempty"`
}

type Status struct {
	Enabled         bool             `json:"enabled"`
	Unlocked        bool             `json:"unlocked"`
	Mounted         bool             `json:"mounted"`
	UnlockedSince   *int64           `json:"unlockedSince"`
	AutoLockMinutes int              `json:"autoLockMinutes"`
	AutoLockAt      *int64           `json:"autoLockAt"`
	Providers       []ProviderStatus `json:"providers"`
	Events          []Event          `json:"events"`
}

// Config do gerenciador. Root é a raiz do drive (montagem principal).
type Config struct {
	Root       string // ex. /mnt/drive
	StatePath  string // ex. /opt/drive/vault-state.json (disco, só ciphertext)
	RunDir     string // tmpfs, ex. /run/minhanuvem-vault
	CacheDir   string // cache VFS do rclone
	RcloneBin  string // padrão "rclone"
	Bootstrap  string // config base herdada (storagebox), opcional
	AutoLockAt string // arquivo com epoch do auto-lock herdado, opcional
}

type mountProc struct {
	cmd  *exec.Cmd
	done chan error
}

type Manager struct {
	cfg Config

	mu            sync.Mutex
	st            *state
	unlocked      bool
	adopted       bool // desbloqueado herdado, sem senha em memória
	kek           []byte
	password      string
	unlockedSince time.Time
	autoLockAt    time.Time
	procs         map[string]*mountProc
	events        []Event
	// ActivityFunc diz se há upload/job em andamento (adia o auto-lock).
	ActivityFunc func() bool
	// OnUnlock é chamado após desbloquear (retomar importações pausadas).
	OnUnlock func()
	// importCancels: importações em andamento, canceladas ao trancar.
	importCancels map[string]context.CancelFunc
	oauthPending  map[string]*oauthPending
	now           func() time.Time
}

func New(cfg Config) (*Manager, error) {
	if cfg.RcloneBin == "" {
		cfg.RcloneBin = "rclone"
	}
	m := &Manager{cfg: cfg, procs: map[string]*mountProc{}, importCancels: map[string]context.CancelFunc{}, oauthPending: map[string]*oauthPending{}, now: time.Now}
	if err := os.MkdirAll(cfg.RunDir, 0700); err != nil {
		return nil, err
	}
	if err := m.loadState(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) loadState() error {
	b, err := os.ReadFile(m.cfg.StatePath)
	if errors.Is(err, os.ErrNotExist) {
		m.st = &state{AutoLockMinutes: 30}
		// Adoção: config herdada em tmpfs + bootstrap => provedor principal.
		if m.cfg.Bootstrap != "" {
			if _, err := os.Stat(m.cfg.Bootstrap); err == nil {
				m.st.Providers = append(m.st.Providers, &Provider{
					ID: "principal", Name: "Storage Box", Slug: "storage-box",
					Type: "storagebox", Primary: true, Enabled: true, Crypt: true,
					Bootstrap: true, Fields: map[string]string{},
				})
			}
		}
		return m.saveStateLocked()
	}
	if err != nil {
		return err
	}
	m.st = &state{}
	if err := json.Unmarshal(b, m.st); err != nil {
		return fmt.Errorf("estado do cofre ilegível: %w", err)
	}
	for _, p := range m.st.Providers {
		p.Fields = map[string]string{}
	}
	return nil
}

// saveStateLocked grava o estado (sem segredos em claro) atomicamente.
// Chamador segura m.mu (ou está na construção).
func (m *Manager) saveStateLocked() error {
	b, err := json.MarshalIndent(m.st, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.cfg.StatePath + ".tmp"
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, m.cfg.StatePath)
}

func (m *Manager) eventLocked(msg string) {
	m.events = append(m.events, Event{At: m.now().Unix(), Msg: msg})
	if len(m.events) > 50 {
		m.events = m.events[len(m.events)-50:]
	}
	log.Printf("cofre: %s", msg)
}

// Start adota uma montagem existente (restart do serviço / migração) e
// liga o watchdog interno.
func (m *Manager) Start() {
	m.mu.Lock()
	defer m.mu.Unlock()
	primary := m.primaryLocked()
	if primary != nil && m.isMountpoint(m.mountpointLocked(primary)) {
		// Montagem viva e config em tmpfs: adota sem pedir senha.
		if _, err := os.Stat(m.runConfigPath()); err == nil {
			m.unlocked = true
			m.adopted = true // adotado sem senha: chave fora da memória
			m.unlockedSince = m.now()
			if m.cfg.AutoLockAt != "" {
				if b, err := os.ReadFile(m.cfg.AutoLockAt); err == nil {
					if epoch, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil && epoch > m.now().Unix() {
						m.autoLockAt = time.Unix(epoch, 0)
					}
				}
			}
			if m.autoLockAt.IsZero() {
				m.scheduleAutoLockLocked()
			}
			m.eventLocked("montagem existente adotada pelo painel")
			// Monta provedores secundários que estejam faltando.
			for _, p := range m.st.Providers {
				if !p.Primary && p.Enabled && !m.isMountpoint(m.mountpointLocked(p)) {
					if err := m.mountLocked(p); err != nil {
						m.eventLocked(fmt.Sprintf("falha ao montar %s: %v", p.Name, err))
					}
				}
			}
		}
	} else if primary != nil && m.hasRunConfig() && m.st.Verifier == "" {
		// Migração: config herdada em tmpfs mas montagem caiu/foi
		// desmontada pra troca — o painel monta sozinho, sem senha.
		m.unlocked = true
		m.adopted = true
		m.unlockedSince = m.now()
		m.scheduleAutoLockLocked()
		if err := m.mountLocked(primary); err != nil {
			m.eventLocked(fmt.Sprintf("falha ao montar o cofre adotado: %v", err))
			m.unlocked = false
			m.adopted = false
		} else {
			m.eventLocked("cofre montado pelo painel a partir da config herdada")
		}
	}
	go m.watchdog()
}

func (m *Manager) hasRunConfig() bool {
	_, err := os.Stat(m.runConfigPath())
	return err == nil
}

func (m *Manager) runConfigPath() string { return filepath.Join(m.cfg.RunDir, "rclone.conf") }

func (m *Manager) primaryLocked() *Provider {
	for _, p := range m.st.Providers {
		if p.Primary {
			return p
		}
	}
	return nil
}

func (m *Manager) mountpointLocked(p *Provider) string {
	if p.Primary {
		return m.cfg.Root
	}
	return filepath.Join(m.cfg.Root, p.Slug)
}

// ProtectedPaths são os pontos de montagem que não podem ser apagados/
// movidos pela listagem.
func (m *Manager) ProtectedPaths() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, p := range m.st.Providers {
		if !p.Primary {
			out = append(out, p.Path())
		}
	}
	return out
}

func (m *Manager) scheduleAutoLockLocked() {
	if m.st.AutoLockMinutes > 0 {
		m.autoLockAt = m.now().Add(time.Duration(m.st.AutoLockMinutes) * time.Minute)
	} else {
		m.autoLockAt = time.Time{}
	}
}

// Status devolve o estado atual. includeProviders só pra admin.
func (m *Manager) Status(includeProviders bool) Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := Status{
		Enabled:         true,
		Unlocked:        m.unlocked,
		AutoLockMinutes: m.st.AutoLockMinutes,
		Providers:       []ProviderStatus{},
		Events:          append([]Event{}, m.events...),
	}
	if primary := m.primaryLocked(); primary != nil {
		st.Mounted = m.isMountpoint(m.mountpointLocked(primary))
	}
	if m.unlocked {
		since := m.unlockedSince.Unix()
		st.UnlockedSince = &since
		if !m.autoLockAt.IsZero() {
			at := m.autoLockAt.Unix()
			st.AutoLockAt = &at
		}
	}
	if includeProviders {
		for _, p := range m.st.Providers {
			st.Providers = append(st.Providers, ProviderStatus{
				ID: p.ID, Name: p.Name, Slug: p.Slug, Type: p.Type,
				Primary: p.Primary, Enabled: p.Enabled, Crypt: p.Crypt,
				Mounted: m.isMountpoint(m.mountpointLocked(p)), Path: p.Path(), Temporary: p.Temporary,
			})
		}
	}
	return st
}

// --- criptografia das credenciais ---

func deriveKEK(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 3, 64*1024, 4, 32)
}

func encryptWith(key, plain []byte) (string, error) {
	if len(key) == 0 {
		return "", ErrKeyRequired
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, plain, nil)), nil
}

func decryptWith(key []byte, enc string) ([]byte, error) {
	if len(key) == 0 {
		return nil, ErrKeyRequired
	}
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(raw) < gcm.NonceSize() {
		return nil, errors.New("ciphertext curto")
	}
	return gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
}

// obscurePassword é o formato "obscured" do rclone (ofuscação reversível
// que o rclone espera na config). Implementado aqui pra senha nunca ir
// como argumento de processo.
func obscurePassword(password string) (string, error) {
	key := []byte{0x9c, 0x93, 0x5b, 0x48, 0x73, 0x0a, 0x55, 0x4d, 0x6b, 0xfd, 0x7c, 0x63, 0xc8, 0x86, 0xa9, 0x2b,
		0xd3, 0x90, 0x19, 0x8e, 0xb8, 0x12, 0x8a, 0xfb, 0xf4, 0xde, 0x16, 0x2b, 0x8b, 0x95, 0xf6, 0x38}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	iv := make([]byte, aes.BlockSize)
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	out := make([]byte, len(password))
	cipher.NewCTR(block, iv).XORKeyStream(out, []byte(password))
	return base64.RawURLEncoding.EncodeToString(append(iv, out...)), nil
}

// revealObscured desfaz o obscurePassword (mesma chave pública do rclone).
func revealObscured(obscured string) (string, error) {
	key := []byte{0x9c, 0x93, 0x5b, 0x48, 0x73, 0x0a, 0x55, 0x4d, 0x6b, 0xfd, 0x7c, 0x63, 0xc8, 0x86, 0xa9, 0x2b,
		0xd3, 0x90, 0x19, 0x8e, 0xb8, 0x12, 0x8a, 0xfb, 0xf4, 0xde, 0x16, 0x2b, 0x8b, 0x95, 0xf6, 0x38}
	raw, err := base64.RawURLEncoding.DecodeString(obscured)
	if err != nil {
		return "", err
	}
	if len(raw) < aes.BlockSize {
		return "", errors.New("obscured curto")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	out := make([]byte, len(raw)-aes.BlockSize)
	cipher.NewCTR(block, raw[:aes.BlockSize]).XORKeyStream(out, raw[aes.BlockSize:])
	return string(out), nil
}

// cryptPasswordFromRaw extrai a senha (desofuscada) da seção [vault] de
// uma config herdada, se existir.
func cryptPasswordFromRaw(raw string) (string, bool) {
	inVault := false
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inVault = line == "[vault]"
			continue
		}
		if inVault && strings.HasPrefix(line, "password =") {
			obs := strings.TrimSpace(strings.TrimPrefix(line, "password ="))
			pw, err := revealObscured(obs)
			if err == nil {
				return pw, true
			}
			return "", false
		}
	}
	return "", false
}

// --- config do rclone ---

func remoteName(p *Provider) string {
	if p.Primary {
		return "vault"
	}
	if p.Crypt {
		return "prov-" + p.ID + "-crypt"
	}
	return "prov-" + p.ID
}

// baseRemote é o destino (remote:caminho) do provedor sem a camada crypt.
func baseRemote(p *Provider) string {
	f := p.Fields
	switch p.Type {
	case "s3":
		return "prov-" + p.ID + ":" + strings.Trim(f["bucket"], "/")
	case "sftp", "webdav":
		return "prov-" + p.ID + ":" + strings.Trim(f["path"], "/")
	case "local":
		return "prov-" + p.ID + ":" + f["path"]
	case "drive", "onedrive", "dropbox", "icloud":
		return "prov-" + p.ID + ":" + strings.Trim(f["path"], "/")
	}
	return "prov-" + p.ID + ":"
}

// buildConfig gera a config completa do rclone a partir dos provedores
// com Fields decifrados. Só deve ser gravada em tmpfs.
func (m *Manager) buildConfigLocked() (string, error) {
	var b strings.Builder
	for _, p := range m.st.Providers {
		if p.Primary {
			raw := p.Fields["rawConfig"]
			if raw == "" {
				return "", errors.New("config do provedor principal indisponível")
			}
			b.WriteString(strings.TrimSpace(raw) + "\n")
			if !strings.Contains(raw, "[vault]") {
				obs, err := obscurePassword(m.password)
				if err != nil {
					return "", err
				}
				fmt.Fprintf(&b, "\n[vault]\ntype = crypt\nremote = storagebox:vault-cifrado\nfilename_encryption = standard\ndirectory_name_encryption = true\npassword = %s\n", obs)
			}
			continue
		}
		if err := writeProviderSection(&b, p, m.password); err != nil {
			return "", err
		}
	}
	return b.String(), nil
}

func writeProviderSection(b *strings.Builder, p *Provider, masterPassword string) error {
	f := p.Fields
	fmt.Fprintf(b, "\n[prov-%s]\n", p.ID)
	switch p.Type {
	case "s3":
		provider := f["provider"]
		if provider == "" {
			provider = "Other"
		}
		fmt.Fprintf(b, "type = s3\nprovider = %s\n", provider)
		if f["endpoint"] != "" {
			fmt.Fprintf(b, "endpoint = %s\n", f["endpoint"])
		}
		if f["region"] != "" {
			fmt.Fprintf(b, "region = %s\n", f["region"])
		}
		fmt.Fprintf(b, "access_key_id = %s\nsecret_access_key = %s\n", f["accessKeyId"], f["secretAccessKey"])
	case "sftp":
		obs, err := obscurePassword(f["password"])
		if err != nil {
			return err
		}
		port := f["port"]
		if port == "" {
			port = "22"
		}
		fmt.Fprintf(b, "type = sftp\nhost = %s\nport = %s\nuser = %s\npass = %s\n", f["host"], port, f["user"], obs)
	case "webdav":
		obs, err := obscurePassword(f["password"])
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "type = webdav\nurl = %s\nvendor = other\nuser = %s\npass = %s\n", f["url"], f["user"], obs)
	case "local":
		b.WriteString("type = local\n")
	case "drive", "onedrive", "dropbox":
		// OAuth: token (JSON do rclone) + client_id/secret próprios.
		// O rclone renova o access token sozinho; o token renovado é
		// recolhido da config tmpfs e recifrado ao trancar.
		rcloneType := map[string]string{"drive": "drive", "onedrive": "onedrive", "dropbox": "dropbox"}[p.Type]
		fmt.Fprintf(b, "type = %s\n", rcloneType)
		if f["clientId"] != "" {
			fmt.Fprintf(b, "client_id = %s\n", f["clientId"])
		}
		if f["clientSecret"] != "" {
			fmt.Fprintf(b, "client_secret = %s\n", f["clientSecret"])
		}
		fmt.Fprintf(b, "token = %s\n", f["token"])
		if p.Type == "drive" {
			b.WriteString("scope = drive\n")
		}
		if p.Type == "onedrive" {
			if f["driveId"] != "" {
				fmt.Fprintf(b, "drive_id = %s\n", f["driveId"])
			}
			driveType := f["driveType"]
			if driveType == "" {
				driveType = "personal"
			}
			fmt.Fprintf(b, "drive_type = %s\n", driveType)
		}
	case "icloud":
		// Experimental (rclone iclouddrive): Apple ID + senha específica
		// de app; 2FA pode exigir trust_token e a sessão expira.
		obs, err := obscurePassword(f["password"])
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "type = iclouddrive\napple_id = %s\npassword = %s\n", f["appleId"], obs)
		if f["trustToken"] != "" {
			fmt.Fprintf(b, "trust_token = %s\n", f["trustToken"])
		}
	default:
		return fmt.Errorf("tipo de provedor desconhecido: %s", p.Type)
	}
	if p.Crypt {
		obs, err := obscurePassword(masterPassword)
		if err != nil {
			return err
		}
		fmt.Fprintf(b, "\n[prov-%s-crypt]\ntype = crypt\nremote = %s\nfilename_encryption = standard\ndirectory_name_encryption = true\npassword = %s\n", p.ID, baseRemote(p), obs)
	}
	return nil
}

func (m *Manager) writeRunConfigLocked() error {
	cfg, err := m.buildConfigLocked()
	if err != nil {
		return err
	}
	return os.WriteFile(m.runConfigPath(), []byte(cfg), 0600)
}

// --- montagem ---

// mountpointChecker é substituível nos testes (rclone fake).
var mountpointChecker func(string) bool

func (m *Manager) isMountpoint(path string) bool {
	if mountpointChecker != nil {
		return mountpointChecker(path)
	}
	b, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(b), "\n") {
		fields := strings.Fields(line)
		// Exige FUSE: bind-mounts do systemd (ReadWritePaths) também
		// aparecem em /proc/mounts e não são a montagem do cofre.
		if len(fields) >= 3 && fields[1] == path && strings.HasPrefix(fields[2], "fuse") {
			return true
		}
	}
	return false
}

// mountHealthyLocked: montagem FUSE morta (rclone morto por OOM) segue
// em /proc/mounts mas stat retorna ENOTCONN — não conta como viva.
func (m *Manager) mountHealthyLocked(p *Provider) bool {
	mp := m.mountpointLocked(p)
	if !m.isMountpoint(mp) {
		return false
	}
	if mountpointChecker != nil {
		return true
	}
	_, err := os.Stat(mp)
	return err == nil
}

func (m *Manager) mountLocked(p *Provider) error {
	mp := m.mountpointLocked(p)
	if m.isMountpoint(mp) {
		return nil
	}
	if err := os.MkdirAll(mp, 0700); err != nil {
		return err
	}
	args := []string{"--config", m.runConfigPath(), "mount", remoteName(p) + ":", mp,
		"--vfs-cache-mode", "writes", "--vfs-write-back", "0s", "--dir-cache-time", "10s", "--poll-interval", "0",
		// allow-other: o fusermount (setuid root) precisa acessar o
		// ponto de montagem dos provedores dentro do cofre principal;
		// umask 077 segue limitando o acesso aos arquivos.
		"--umask", "077", "--allow-other", "--allow-non-empty"}
	if m.cfg.CacheDir != "" {
		args = append(args, "--cache-dir", m.cfg.CacheDir)
	}
	cmd := exec.Command(m.cfg.RcloneBin, args...)
	cmd.Env = append(os.Environ(), "GOMEMLIMIT=192MiB", "GOGC=50")
	cmd.Stdout = nil
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	m.procs[p.ID] = &mountProc{cmd: cmd, done: exited}
	go func() { exited <- cmd.Wait() }()
	deadline := m.now().Add(45 * time.Second)
	for m.now().Before(deadline) {
		if m.isMountpoint(mp) {
			m.eventLocked(fmt.Sprintf("provedor %s montado em %s", p.Name, p.Path()))
			return nil
		}
		select {
		case err := <-exited:
			delete(m.procs, p.ID)
			return fmt.Errorf("montagem de %s falhou (%v): %s", p.Name, err, sanitize(stderr.String()))
		case <-time.After(250 * time.Millisecond):
		}
	}
	_ = cmd.Process.Kill()
	return fmt.Errorf("montagem de %s não ficou pronta: %s", p.Name, sanitize(stderr.String()))
}

func (m *Manager) unmountLocked(p *Provider) {
	mp := m.mountpointLocked(p)
	wasMounted := m.isMountpoint(mp)
	if wasMounted {
		// -u normal; se ocupado, -uz (lazy) pra trancar mesmo assim.
		if err := exec.Command("fusermount3", "-u", mp).Run(); err != nil {
			_ = exec.Command("fusermount3", "-uz", mp).Run()
		}
	}
	if proc, ok := m.procs[p.ID]; ok {
		if proc.cmd.Process != nil {
			// SIGTERM: rclone desmonta e termina de subir o cache.
			_ = proc.cmd.Process.Signal(syscall.SIGTERM)
		}
		// Espera o rclone terminar de subir o cache VFS antes de
		// matar: trancar não pode perder arquivo recém-enviado.
		select {
		case <-proc.done:
		case <-time.After(120 * time.Second):
			if proc.cmd.Process != nil {
				_ = proc.cmd.Process.Kill()
			}
			<-proc.done
		}
		delete(m.procs, p.ID)
	}
}

func sanitize(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 300 {
		s = s[len(s)-300:]
	}
	return s
}

// testRemote roda `rclone lsd` com uma config temporária em tmpfs.
func (m *Manager) testRemote(configText, remote string) error {
	tmp, err := os.CreateTemp(m.cfg.RunDir, "test-*.conf")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := os.Chmod(tmp.Name(), 0600); err != nil {
		return err
	}
	if _, err := tmp.WriteString(configText); err != nil {
		return err
	}
	tmp.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, m.cfg.RcloneBin, "--config", tmp.Name(),
		"lsd", remote, "--max-depth", "1").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s", sanitize(string(out)))
	}
	return nil
}

// --- desbloquear / trancar ---

// NeedsKey diz se a montagem está adotada sem a senha/chave em memória
// (restart do serviço): ações que cifram credenciais pedem a senha antes.
func (m *Manager) NeedsKey() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.unlocked && m.adopted
}

// keyErrLocked distingue cofre trancado de montagem adotada sem chave.
func (m *Manager) keyErrLocked() error {
	if m.unlocked {
		return ErrKeyRequired
	}
	return ErrLocked
}

// Unlock valida a senha, decifra as credenciais, gera a config em tmpfs
// e monta todos os provedores habilitados.
func (m *Manager) Unlock(password string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.unlocked && !m.adopted {
		return nil
	}
	primary := m.primaryLocked()
	if m.st.Verifier != "" {
		salt, err := base64.StdEncoding.DecodeString(m.st.Salt)
		if err != nil {
			return err
		}
		kek := deriveKEK(password, salt)
		plain, err := decryptWith(kek, m.st.Verifier)
		if err != nil || string(plain) != verifierPlain {
			return ErrWrongPassword
		}
		for _, p := range m.st.Providers {
			if p.CredsEnc == "" {
				continue
			}
			raw, err := decryptWith(kek, p.CredsEnc)
			if err != nil {
				return fmt.Errorf("credenciais de %s ilegíveis", p.Name)
			}
			p.Fields = map[string]string{}
			if err := json.Unmarshal(raw, &p.Fields); err != nil {
				return err
			}
		}
		m.kek = kek
		m.password = password
	} else {
		// Primeiro desbloqueio com senha (migração): valida tentando
		// listar o cofre cifrado; se abrir, a senha está certa.
		if primary == nil || m.cfg.Bootstrap == "" {
			return errors.New("cofre sem provedor principal configurado")
		}
		raw, err := os.ReadFile(m.cfg.Bootstrap)
		if err != nil {
			return err
		}
		// Se a config herdada já tem [vault], a senha digitada tem que ser
		// a do crypt — listar um cofre vazio aceitaria qualquer senha.
		if cryptPw, ok := cryptPasswordFromRaw(string(raw)); ok &&
			subtle.ConstantTimeCompare([]byte(cryptPw), []byte(password)) != 1 {
			return ErrWrongPassword
		}
		primary.Fields = map[string]string{"rawConfig": string(raw)}
		m.password = password
		cfgText, err := m.buildConfigLocked()
		if err != nil {
			m.password = ""
			return err
		}
		if err := m.testRemote(cfgText, "vault:"); err != nil {
			m.password = ""
			primary.Fields = map[string]string{}
			return ErrWrongPassword
		}
		// Senha certa: cria verificador e cifra as credenciais com ela.
		salt := make([]byte, 16)
		if _, err := rand.Read(salt); err != nil {
			return err
		}
		m.st.Salt = base64.StdEncoding.EncodeToString(salt)
		m.kek = deriveKEK(password, salt)
		verifier, err := encryptWith(m.kek, []byte(verifierPlain))
		if err != nil {
			return err
		}
		m.st.Verifier = verifier
		if err := m.encryptCredsLocked(primary); err != nil {
			return err
		}
		primary.Bootstrap = false
		if err := m.saveStateLocked(); err != nil {
			return err
		}
		_ = os.Remove(m.cfg.Bootstrap)
		m.eventLocked("credenciais do provedor principal cifradas com a senha do cofre")
	}
	if err := m.writeRunConfigLocked(); err != nil {
		return err
	}
	// Monta principal primeiro; secundários dentro dele.
	ordered := append([]*Provider{}, m.st.Providers...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Primary && !ordered[j].Primary })
	for _, p := range ordered {
		if !p.Enabled {
			continue
		}
		if err := m.mountLocked(p); err != nil {
			if p.Primary {
				m.lockLocked()
				return err
			}
			m.eventLocked(fmt.Sprintf("falha ao montar %s: %v", p.Name, err))
		}
	}
	m.unlocked = true
	m.adopted = false
	m.unlockedSince = m.now()
	m.scheduleAutoLockLocked()
	m.eventLocked("cofre desbloqueado pelo painel")
	if m.OnUnlock != nil {
		go m.OnUnlock()
	}
	return nil
}

func (m *Manager) encryptCredsLocked(p *Provider) error {
	raw, err := json.Marshal(p.Fields)
	if err != nil {
		return err
	}
	enc, err := encryptWith(m.kek, raw)
	if err != nil {
		return err
	}
	p.CredsEnc = enc
	return nil
}

// Lock desmonta tudo, apaga a config de tmpfs e limpa a senha da memória.
func (m *Manager) Lock() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.lockLocked()
	m.eventLocked("cofre trancado")
}

func (m *Manager) lockLocked() {
	// Importações em andamento pausam (retomam no próximo desbloqueio,
	// pulando o que já copiou) e tokens OAuth renovados pelo rclone são
	// recolhidos da config tmpfs e recifrados antes de apagar a config.
	for _, cancel := range m.importCancels {
		cancel()
	}
	m.syncTokensLocked()
	// Secundários primeiro (estão dentro do principal).
	for _, p := range m.st.Providers {
		if !p.Primary {
			m.unmountLocked(p)
		}
	}
	if primary := m.primaryLocked(); primary != nil {
		m.unmountLocked(primary)
	}
	_ = os.Remove(m.runConfigPath())
	m.unlocked = false
	m.adopted = false
	m.password = ""
	m.kek = nil
	m.autoLockAt = time.Time{}
	for _, p := range m.st.Providers {
		p.Fields = map[string]string{}
	}
}

// Remount remonta o que estiver faltando (desbloqueado).
func (m *Manager) Remount() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.unlocked {
		return ErrLocked
	}
	for _, p := range m.st.Providers {
		if p.Enabled && !m.isMountpoint(m.mountpointLocked(p)) {
			if err := m.mountLocked(p); err != nil {
				return err
			}
		}
	}
	return nil
}

// SetAutoLockMinutes ajusta o auto-lock (0 = nunca).
func (m *Manager) SetAutoLockMinutes(minutes int) error {
	if minutes < 0 || minutes > 1440 {
		return errors.New("auto-lock fora da faixa (0 a 1440 minutos)")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st.AutoLockMinutes = minutes
	if m.unlocked {
		m.scheduleAutoLockLocked()
	}
	return m.saveStateLocked()
}

func (m *Manager) watchdog() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		m.mu.Lock()
		if m.unlocked {
			// Remontagem primeiro: adiar o auto-lock não pode pular isto.
			for _, p := range m.st.Providers {
				if p.Enabled && !m.mountHealthyLocked(p) {
					m.eventLocked(fmt.Sprintf("montagem de %s caiu; remontando", p.Name))
					if m.isMountpoint(m.mountpointLocked(p)) {
						_ = exec.Command("fusermount3", "-uz", m.mountpointLocked(p)).Run()
					}
					if err := m.mountLocked(p); err != nil {
						m.eventLocked(fmt.Sprintf("falha ao remontar %s: %v", p.Name, err))
					}
				}
			}
			if !m.autoLockAt.IsZero() && m.now().After(m.autoLockAt) {
				if m.ActivityFunc != nil && m.ActivityFunc() {
					m.autoLockAt = m.now().Add(5 * time.Minute)
					m.eventLocked("auto-lock adiado: envio/tarefa em andamento")
				} else {
					m.lockLocked()
					m.eventLocked("cofre trancado automaticamente (auto-lock)")
				}
			}
		}
		m.mu.Unlock()
	}
}

// --- provedores ---

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func slugify(name string) string {
	s := slugRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-")
	return strings.Trim(s, "-")
}

var secretFields = map[string]bool{"secretAccessKey": true, "password": true, "rawConfig": true, "token": true, "clientSecret": true, "trustToken": true}

// PublicFields devolve os campos não-secretos pra UI.
func (p *Provider) PublicFields() map[string]string {
	out := map[string]string{}
	for k, v := range p.Fields {
		if !secretFields[k] {
			out[k] = v
		}
	}
	return out
}

func (p *Provider) HasSecret() bool {
	for k := range p.Fields {
		if secretFields[k] && p.Fields[k] != "" {
			return true
		}
	}
	return p.CredsEnc != "" || p.Bootstrap
}

// Providers lista os provedores (campos decifrados só se desbloqueado).
func (m *Manager) Providers() []*Provider {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]*Provider{}, m.st.Providers...)
}

func validateProvider(p *Provider) error {
	if strings.TrimSpace(p.Name) == "" {
		return errors.New("nome é obrigatório")
	}
	f := p.Fields
	switch p.Type {
	case "s3":
		if f["bucket"] == "" || f["accessKeyId"] == "" || f["secretAccessKey"] == "" {
			return errors.New("S3 precisa de bucket, access key e secret key")
		}
	case "sftp":
		if f["host"] == "" || f["user"] == "" || f["password"] == "" {
			return errors.New("SFTP precisa de host, usuário e senha")
		}
	case "webdav":
		if f["url"] == "" || f["user"] == "" || f["password"] == "" {
			return errors.New("WebDAV precisa de URL, usuário e senha")
		}
	case "local":
		if !filepath.IsAbs(f["path"]) {
			return errors.New("pasta local precisa de caminho absoluto")
		}
	case "drive", "onedrive", "dropbox":
		if f["token"] == "" {
			return errors.New("conecte com OAuth ou cole o token do rclone authorize")
		}
	case "icloud":
		if f["appleId"] == "" || f["password"] == "" {
			return errors.New("iCloud precisa de Apple ID e senha específica de app")
		}
	default:
		return fmt.Errorf("tipo não suportado: %s", p.Type)
	}
	return nil
}

// TestProvider testa a conexão de um provedor ainda não salvo (ou salvo).
func (m *Manager) TestProvider(p *Provider) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.unlocked || m.adopted {
		return m.keyErrLocked()
	}
	if p.ID == "" {
		p.ID = "teste"
	}
	var b strings.Builder
	if err := writeProviderSection(&b, p, m.password); err != nil {
		return err
	}
	remote := remoteName(p) + ":"
	if !p.Crypt {
		remote = baseRemote(p)
	}
	return m.testRemote(b.String(), remote)
}

// AddProvider testa, salva (credenciais cifradas) e monta um provedor.
func (m *Manager) AddProvider(name, typ string, crypt bool, fields map[string]string) (*Provider, error) {
	return m.AddProviderTemporary(name, typ, crypt, fields, false)
}

func (m *Manager) AddProviderTemporary(name, typ string, crypt bool, fields map[string]string, temporary bool) (*Provider, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.unlocked || m.adopted {
		return nil, m.keyErrLocked()
	}
	p := &Provider{
		ID:        strconv.FormatInt(m.now().UnixNano(), 36),
		Name:      strings.TrimSpace(name),
		Slug:      slugify(name),
		Type:      typ,
		Enabled:   true,
		Crypt:     crypt,
		Fields:    fields,
		Temporary: temporary,
	}
	if p.Slug == "" {
		return nil, errors.New("nome inválido")
	}
	for _, other := range m.st.Providers {
		if other.Slug == p.Slug {
			return nil, fmt.Errorf("já existe um provedor com a pasta %s", p.Slug)
		}
	}
	if err := validateProvider(p); err != nil {
		return nil, err
	}
	// Testa antes de salvar/montar.
	var b strings.Builder
	if err := writeProviderSection(&b, p, m.password); err != nil {
		return nil, err
	}
	remote := remoteName(p) + ":"
	if !p.Crypt {
		remote = baseRemote(p)
	}
	if err := m.testRemote(b.String(), remote); err != nil {
		return nil, fmt.Errorf("conexão falhou: %w", err)
	}
	if err := m.encryptCredsLocked(p); err != nil {
		return nil, err
	}
	m.st.Providers = append(m.st.Providers, p)
	if err := m.saveStateLocked(); err != nil {
		return nil, err
	}
	if err := m.writeRunConfigLocked(); err != nil {
		return nil, err
	}
	if err := m.mountLocked(p); err != nil {
		m.eventLocked(fmt.Sprintf("provedor %s salvo, mas montagem falhou: %v", p.Name, err))
		return p, nil
	}
	m.eventLocked(fmt.Sprintf("provedor %s conectado", p.Name))
	return p, nil
}

// UpdateProvider edita um provedor (segredo vazio = manter o atual).
func (m *Manager) UpdateProvider(id, name string, crypt, enabled bool, fields map[string]string) (*Provider, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.unlocked || m.adopted {
		return nil, m.keyErrLocked()
	}
	var p *Provider
	for _, cand := range m.st.Providers {
		if cand.ID == id {
			p = cand
		}
	}
	if p == nil {
		return nil, ErrNotFound
	}
	if p.Primary {
		p.Name = strings.TrimSpace(name)
		if err := m.saveStateLocked(); err != nil {
			return nil, err
		}
		return p, nil
	}
	merged := map[string]string{}
	for k, v := range p.Fields {
		merged[k] = v
	}
	for k, v := range fields {
		if secretFields[k] && v == "" {
			continue
		}
		merged[k] = v
	}
	candidate := *p
	candidate.Name = strings.TrimSpace(name)
	candidate.Crypt = crypt
	candidate.Enabled = enabled
	candidate.Fields = merged
	if err := validateProvider(&candidate); err != nil {
		return nil, err
	}
	m.unmountLocked(p)
	*p = candidate
	if err := m.encryptCredsLocked(p); err != nil {
		return nil, err
	}
	if err := m.saveStateLocked(); err != nil {
		return nil, err
	}
	if err := m.writeRunConfigLocked(); err != nil {
		return nil, err
	}
	if p.Enabled {
		if err := m.mountLocked(p); err != nil {
			m.eventLocked(fmt.Sprintf("falha ao montar %s após edição: %v", p.Name, err))
		}
	}
	m.eventLocked(fmt.Sprintf("provedor %s atualizado", p.Name))
	return p, nil
}

// RemoveProvider desconecta o provedor. NÃO apaga nada no provedor.
func (m *Manager) RemoveProvider(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var p *Provider
	idx := -1
	for i, cand := range m.st.Providers {
		if cand.ID == id {
			p, idx = cand, i
		}
	}
	if p == nil {
		return ErrNotFound
	}
	if p.Primary {
		return ErrPrimary
	}
	m.unmountLocked(p)
	// Remove a pastinha vazia de montagem dentro do cofre principal.
	_ = os.Remove(m.mountpointLocked(p))
	m.st.Providers = append(m.st.Providers[:idx], m.st.Providers[idx+1:]...)
	if err := m.saveStateLocked(); err != nil {
		return err
	}
	if m.unlocked && !m.adopted {
		_ = m.writeRunConfigLocked()
	}
	m.eventLocked(fmt.Sprintf("provedor %s desconectado (dados no provedor intactos)", p.Name))
	return nil
}
