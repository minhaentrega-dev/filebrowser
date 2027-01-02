package vault

// Importação servidor→servidor: copia de um provedor conectado (outro
// Storage Box, S3, WebDAV, Google Drive, OneDrive, Dropbox, iCloud...)
// direto pro cofre, sem passar pelo navegador.
//
// Regras de criptografia (sem exceção): o destino é sempre um remote
// crypt (conteúdo + nome de arquivo + nome de pasta cifrados, igual ao
// resto do cofre). Destino em provedor com crypt desligado é BLOQUEADO.
// A cópia é remote→remote (rclone copy), sem arquivo temporário em claro
// no disco da VPS. Origem é somente leitura: copy, nunca sync/move/delete.

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var ErrDestNotEncrypted = errors.New("destino sem criptografia: importação bloqueada — ligue o crypt do provedor destino ou importe pro cofre principal")

type ImportEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	IsDir   bool   `json:"isDir"`
	Size    int64  `json:"size"`
	ModTime string `json:"modTime,omitempty"`
}

type ImportEstimate struct {
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"`
	Known bool  `json:"known"`
}

type ImportSpec struct {
	ProviderID string
	Paths      []string // caminhos na origem ("" ou "/" = raiz)
	Dest       string   // pasta destino no drive ("/Importados", "/slug/...")
	Overwrite  bool     // false = pular existentes
	BwLimit    string   // ex. "5M"; vazio = sem limite
	// Move apaga cada item da origem DEPOIS de copiar e verificar
	// (contagem+bytes) no destino cifrado. Falha = não apaga.
	Move bool
}

type ImportProgress struct {
	BytesTotal   int64
	BytesDone    int64
	FilesTotal   int64
	FilesDone    int64
	FilesSkipped int64
	FilesDeleted int64
	SpeedBps     int64
	EtaSeconds   int64
}

// cleanSourcePath valida um caminho na origem (sem escapar da raiz).
func cleanSourcePath(p string) (string, error) {
	p = strings.TrimSpace(p)
	p = strings.Trim(p, "/")
	if p == "" {
		return "", nil
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." || seg == "." {
			return "", fmt.Errorf("caminho inválido na origem: %s", p)
		}
	}
	return path.Clean(p), nil
}

func (m *Manager) providerByIDLocked(id string) *Provider {
	for _, p := range m.st.Providers {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// sourceRemote é o remote de leitura do provedor (decifrado se crypt).
func sourceRemote(p *Provider) string {
	if p.Primary {
		return "vault:"
	}
	if p.Crypt {
		return "prov-" + p.ID + "-crypt:"
	}
	return baseRemote(p)
}

// destRemote resolve a pasta destino do drive pro remote crypt direto.
// Bloqueia destino sem criptografia.
func (m *Manager) destRemoteLocked(dest string) (remote string, destProvider *Provider, sub string, err error) {
	dest = "/" + strings.Trim(dest, "/")
	for _, p := range m.st.Providers {
		if p.Primary {
			continue
		}
		if dest == "/"+p.Slug || strings.HasPrefix(dest, "/"+p.Slug+"/") {
			if !p.Crypt {
				return "", nil, "", ErrDestNotEncrypted
			}
			sub = strings.Trim(strings.TrimPrefix(dest, "/"+p.Slug), "/")
			return "prov-" + p.ID + "-crypt:" + sub, p, sub, nil
		}
	}
	primary := m.primaryLocked()
	if primary == nil {
		return "", nil, "", errors.New("cofre sem provedor principal")
	}
	sub = strings.Trim(dest, "/")
	return "vault:" + sub, primary, sub, nil
}

// ValidateImportDest confere o destino (criptografia) sem importar.
func (m *Manager) ValidateImportDest(dest string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, _, _, err := m.destRemoteLocked(dest)
	return err
}

// joinRemote junta remote (com ou sem caminho base) + caminho relativo.
func joinRemote(remote, rel string) string {
	if rel == "" {
		return remote
	}
	if strings.HasSuffix(remote, ":") || strings.HasSuffix(remote, "/") {
		return remote + rel
	}
	return remote + "/" + rel
}

func (m *Manager) rcloneCmd(ctx context.Context, args ...string) *exec.Cmd {
	full := append([]string{"--config", m.runConfigPath()}, args...)
	cmd := exec.CommandContext(ctx, m.cfg.RcloneBin, full...)
	// VPS de 1GB: limita o heap do rclone pra importação não derrubar
	// o painel/montagem por OOM.
	cmd.Env = append(os.Environ(), "GOMEMLIMIT=160MiB", "GOGC=50")
	return cmd
}

// ErrPrimarySource: o provedor principal é o destino cifrado do cofre,
// nunca origem de importação.
var ErrPrimarySource = errors.New("o provedor principal é o destino do cofre, não uma origem de importação — conecte uma conta externa")

type lsjsonEntry struct {
	Name    string `json:"Name"`
	Path    string `json:"Path"`
	Size    int64  `json:"Size"`
	IsDir   bool   `json:"IsDir"`
	ModTime string `json:"ModTime"`
}

// Browse lista uma pasta da origem (somente leitura).
func (m *Manager) Browse(providerID, dir string) ([]ImportEntry, error) {
	clean, err := cleanSourcePath(dir)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if !m.unlocked {
		m.mu.Unlock()
		return nil, ErrLocked
	}
	p := m.providerByIDLocked(providerID)
	if p == nil {
		m.mu.Unlock()
		return nil, ErrNotFound
	}
	if p.Primary {
		m.mu.Unlock()
		return nil, ErrPrimarySource
	}
	remote := sourceRemote(p)
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := m.rcloneCmd(ctx, "lsjson", "--max-depth", "1", joinRemote(remote, clean)).Output()
	if err != nil {
		return nil, fmt.Errorf("listar origem falhou: %s", exitStderr(err))
	}
	var raw []lsjsonEntry
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	entries := make([]ImportEntry, 0, len(raw))
	for _, e := range raw {
		full := e.Name
		if clean != "" {
			full = clean + "/" + e.Name
		}
		entries = append(entries, ImportEntry{
			Name: e.Name, Path: full, IsDir: e.IsDir, Size: e.Size, ModTime: e.ModTime,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	return entries, nil
}

// Estimate soma arquivos/bytes da seleção (rclone size por item).
func (m *Manager) Estimate(providerID string, paths []string) (ImportEstimate, error) {
	m.mu.Lock()
	if !m.unlocked {
		m.mu.Unlock()
		return ImportEstimate{}, ErrLocked
	}
	p := m.providerByIDLocked(providerID)
	if p == nil {
		m.mu.Unlock()
		return ImportEstimate{}, ErrNotFound
	}
	if p.Primary {
		m.mu.Unlock()
		return ImportEstimate{}, ErrPrimarySource
	}
	remote := sourceRemote(p)
	m.mu.Unlock()

	est := ImportEstimate{Known: true}
	for _, item := range paths {
		clean, err := cleanSourcePath(item)
		if err != nil {
			return est, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		out, err := m.rcloneCmd(ctx, "size", "--json", joinRemote(remote, clean)).Output()
		cancel()
		if err != nil {
			est.Known = false
			continue
		}
		var sz struct {
			Count int64 `json:"count"`
			Bytes int64 `json:"bytes"`
		}
		if err := json.Unmarshal(out, &sz); err != nil {
			est.Known = false
			continue
		}
		est.Files += sz.Count
		est.Bytes += sz.Bytes
	}
	return est, nil
}

func exitStderr(err error) string {
	var ee *exec.ExitError
	if errors.As(err, &ee) && len(ee.Stderr) > 0 {
		return sanitize(string(ee.Stderr))
	}
	return sanitize(err.Error())
}

var bwLimitRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?[kKmMgG]?$`)

// RunImport executa a cópia item a item. onItem(idx, err) reporta cada
// item; onProgress recebe o progresso agregado (~1s). Se o cofre trancar
// no meio, retorna ErrLocked (job pausa e retoma no desbloqueio, pulando
// o que já copiou — copy é idempotente).
func (m *Manager) RunImport(ctx context.Context, jobID string, spec ImportSpec,
	onProgress func(ImportProgress), onItem func(idx int, err error, deleted bool)) error {
	if spec.BwLimit != "" && !bwLimitRe.MatchString(spec.BwLimit) {
		return fmt.Errorf("limite de banda inválido: %s", spec.BwLimit)
	}
	m.mu.Lock()
	if !m.unlocked {
		m.mu.Unlock()
		return ErrLocked
	}
	src := m.providerByIDLocked(spec.ProviderID)
	if src == nil {
		m.mu.Unlock()
		return ErrNotFound
	}
	if src.Primary {
		m.mu.Unlock()
		return ErrPrimarySource
	}
	srcRemote := sourceRemote(src)
	destRemote, destProvider, destSub, err := m.destRemoteLocked(spec.Dest)
	if err != nil {
		m.mu.Unlock()
		return err
	}
	// Não importar uma pasta pra dentro dela mesma.
	if src.ID == destProvider.ID {
		for _, item := range spec.Paths {
			clean, _ := cleanSourcePath(item)
			if clean != "" && (destSub == clean || strings.HasPrefix(destSub, clean+"/")) {
				m.mu.Unlock()
				return errors.New("destino dentro da própria pasta de origem")
			}
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	m.importCancels[jobID] = cancel
	m.mu.Unlock()
	defer func() {
		cancel()
		m.mu.Lock()
		delete(m.importCancels, jobID)
		m.mu.Unlock()
	}()

	// Estimativa pra barra de progresso (best-effort).
	est, _ := m.Estimate(spec.ProviderID, spec.Paths)
	prog := ImportProgress{BytesTotal: est.Bytes, FilesTotal: est.Files}
	if onProgress != nil {
		onProgress(prog)
	}

	var firstErr error
	for idx, item := range spec.Paths {
		clean, err := cleanSourcePath(item)
		deleted := false
		if err == nil {
			err = m.importItem(ctx, srcRemote, clean, destRemote, spec, &prog, onProgress)
		}
		// Mover: só apaga da origem depois de copiar E verificar
		// (contagem+bytes iguais) no destino cifrado.
		if err == nil && spec.Move {
			if clean == "" {
				err = errors.New("mover a raiz inteira não é permitido; selecione os itens")
			} else if nFiles, verr := m.verifyImported(ctx, srcRemote, clean, destRemote); verr != nil {
				err = fmt.Errorf("copiado, mas verificação falhou — origem mantida: %w", verr)
			} else if derr := m.deleteFromSource(ctx, srcRemote, clean); derr != nil {
				err = fmt.Errorf("copiado e verificado, mas apagar da origem falhou: %w", derr)
			} else {
				deleted = true
				prog.FilesDeleted += nFiles
				if onProgress != nil {
					onProgress(prog)
				}
			}
		}
		if err != nil && (errors.Is(err, ErrLocked) || ctx.Err() != nil) {
			// Trancou/cancelou: itens restantes ficam pendentes.
			if m.isLocked() {
				return ErrLocked
			}
			return ctx.Err()
		}
		if onItem != nil {
			onItem(idx, err, deleted)
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// remoteSize devolve (arquivos, bytes) de um caminho remoto.
func (m *Manager) remoteSize(ctx context.Context, remote string) (int64, int64, error) {
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	out, err := m.rcloneCmd(ctx, "size", "--json", remote).Output()
	if err != nil {
		return 0, 0, fmt.Errorf("%s", exitStderr(err))
	}
	var sz struct {
		Count int64 `json:"count"`
		Bytes int64 `json:"bytes"`
	}
	if err := json.Unmarshal(out, &sz); err != nil {
		return 0, 0, err
	}
	return sz.Count, sz.Bytes, nil
}

// destForItem espelha a regra do importItem: pasta/arquivo entra com o
// próprio nome dentro do destino.
func destForItem(destRemote, clean string) string {
	return strings.TrimSuffix(destRemote, "/") + "/" + path.Base(clean)
}

func (m *Manager) verifyImported(ctx context.Context, srcRemote, clean, destRemote string) (int64, error) {
	srcFiles, srcBytes, err := m.remoteSize(ctx, joinRemote(srcRemote, clean))
	if err != nil {
		return 0, err
	}
	dstFiles, dstBytes, err := m.remoteSize(ctx, destForItem(destRemote, clean))
	if err != nil {
		return 0, err
	}
	if srcFiles != dstFiles || srcBytes != dstBytes {
		return 0, fmt.Errorf("destino tem %d arquivos/%d bytes, origem %d/%d", dstFiles, dstBytes, srcFiles, srcBytes)
	}
	return srcFiles, nil
}

func (m *Manager) deleteFromSource(ctx context.Context, srcRemote, clean string) error {
	src := joinRemote(srcRemote, clean)
	// Arquivo ou pasta?
	statCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	out, err := m.rcloneCmd(statCtx, "lsjson", "--stat", src).Output()
	cancel()
	if err != nil {
		return fmt.Errorf("%s", exitStderr(err))
	}
	var st lsjsonEntry
	_ = json.Unmarshal(out, &st)
	verb := "deletefile"
	if st.IsDir {
		verb = "purge"
	}
	delCtx, cancel2 := context.WithTimeout(ctx, 300*time.Second)
	defer cancel2()
	if out, err := m.rcloneCmd(delCtx, verb, src).CombinedOutput(); err != nil {
		return fmt.Errorf("%s", sanitize(string(out)))
	}
	return nil
}

func (m *Manager) isLocked() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.unlocked
}

func (m *Manager) importItem(ctx context.Context, srcRemote, clean, destRemote string,
	spec ImportSpec, prog *ImportProgress, onProgress func(ImportProgress)) error {
	src := joinRemote(srcRemote, clean)
	// Arquivo ou pasta? lsjson --stat responde um objeto só.
	isDir := true
	statCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	out, err := m.rcloneCmd(statCtx, "lsjson", "--stat", src).Output()
	cancel()
	if err != nil {
		return fmt.Errorf("%s: %s", clean, exitStderr(err))
	}
	var st lsjsonEntry
	if err := json.Unmarshal(out, &st); err == nil {
		isDir = st.IsDir
	}

	baseBytes, baseFiles, baseSkipped := prog.BytesDone, prog.FilesDone, prog.FilesSkipped
	args := []string{}
	dst := destRemote
	if clean == "" {
		args = append(args, "copy", src, dst)
	} else if isDir {
		// Mantém a estrutura: pasta entra com o próprio nome no destino.
		dst = strings.TrimSuffix(dst, "/") + "/" + path.Base(clean)
		args = append(args, "copy", src, dst)
	} else {
		dst = strings.TrimSuffix(dst, "/") + "/" + path.Base(clean)
		args = append(args, "copyto", src, dst)
	}
	// 5 arquivos em paralelo (pedido do Fabricio) com buffer enxuto
	// por transfer pra caber na VPS de 1GB.
	args = append(args,
		"--transfers", "5", "--checkers", "8",
		"--buffer-size", "4M", "--multi-thread-streams", "2",
		"--stats", "1s", "--progress",
		"--retries", "3", "--low-level-retries", "10",
	)
	if args[0] == "copy" {
		// --create-empty-src-dirs não existe no copyto.
		args = append(args, "--create-empty-src-dirs")
	}
	if !spec.Overwrite {
		args = append(args, "--ignore-existing")
	}
	if spec.BwLimit != "" {
		args = append(args, "--bwlimit", spec.BwLimit)
	}

	cmd := m.rcloneCmd(ctx, args...)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	cmd.Stdout = nil
	if err := cmd.Start(); err != nil {
		return err
	}
	var tail []string
	scanner := bufio.NewScanner(stderr)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) != "" {
			tail = append(tail, line)
			if len(tail) > 5 {
				tail = tail[len(tail)-5:]
			}
		}
		if parseStatsLine(line, prog, baseBytes, baseFiles, baseSkipped) && onProgress != nil {
			onProgress(*prog)
		}
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Prefere as linhas de erro de verdade, sem o usage do rclone.
		var errs []string
		for _, l := range tail {
			if strings.Contains(l, "ERROR") || strings.Contains(l, "Fatal") || strings.Contains(l, "NOTICE") {
				errs = append(errs, l)
			}
		}
		if len(errs) == 0 {
			errs = tail
		}
		return fmt.Errorf("%s: %s", clean, sanitize(strings.Join(errs, " ")))
	}
	if onProgress != nil {
		onProgress(*prog)
	}
	return nil
}

var (
	statsBytesRe  = regexp.MustCompile(`Transferred:\s+([\d.]+)\s*([KMGT]?i?B)\s*/\s*([\d.]+)\s*([KMGT]?i?B),\s*\d+%,\s*([\d.]+)\s*([KMGT]?i?B)/s,\s*ETA\s+(\S+)`)
	statsFilesRe  = regexp.MustCompile(`Transferred:\s+(\d+)\s*/\s*(\d+),\s*\d+%`)
	statsChecksRe = regexp.MustCompile(`Checks:\s+(\d+)\s*/\s*(\d+)`)
)

func parseSize(num, unit string) int64 {
	v, _ := strconv.ParseFloat(num, 64)
	mult := map[string]float64{
		"B": 1, "KiB": 1024, "MiB": 1024 * 1024, "GiB": 1024 * 1024 * 1024, "TiB": 1024 * 1024 * 1024 * 1024,
		"KB": 1000, "MB": 1000 * 1000, "GB": 1000 * 1000 * 1000, "TB": 1000 * 1000 * 1000 * 1000,
		"kB": 1000,
	}
	if m, ok := mult[unit]; ok {
		v *= m
	}
	return int64(v)
}

func parseETA(s string) int64 {
	if s == "-" {
		return 0
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0
	}
	return int64(d.Seconds())
}

// parseStatsLine atualiza o progresso agregado a partir de uma linha de
// stats do rclone. Retorna true se algo mudou.
func parseStatsLine(line string, prog *ImportProgress, baseBytes, baseFiles, baseSkipped int64) bool {
	if m := statsBytesRe.FindStringSubmatch(line); m != nil {
		prog.BytesDone = baseBytes + parseSize(m[1], m[2])
		if total := parseSize(m[3], m[4]); total > 0 && prog.BytesTotal == 0 {
			prog.BytesTotal = total
		}
		prog.SpeedBps = parseSize(m[5], m[6])
		prog.EtaSeconds = parseETA(m[7])
		return true
	}
	if m := statsFilesRe.FindStringSubmatch(line); m != nil {
		done, _ := strconv.ParseInt(m[1], 10, 64)
		prog.FilesDone = baseFiles + done
		return true
	}
	if m := statsChecksRe.FindStringSubmatch(line); m != nil {
		checked, _ := strconv.ParseInt(m[1], 10, 64)
		skipped := checked - (prog.FilesDone - baseFiles)
		if skipped < 0 {
			skipped = 0
		}
		prog.FilesSkipped = baseSkipped + skipped
		return true
	}
	return false
}

// --- tokens OAuth renovados ---

// syncTokensLocked recolhe token/trust_token atualizados pelo rclone na
// config tmpfs e recifra no estado. Chamador segura m.mu.
func (m *Manager) syncTokensLocked() {
	if m.kek == nil {
		return
	}
	b, err := os.ReadFile(m.runConfigPath())
	if err != nil {
		return
	}
	sections := parseINI(string(b))
	changed := false
	for _, p := range m.st.Providers {
		sec, ok := sections["prov-"+p.ID]
		if !ok {
			continue
		}
		for field, key := range map[string]string{"token": "token", "trustToken": "trust_token"} {
			if v, ok := sec[key]; ok && v != "" && p.Fields[field] != v {
				p.Fields[field] = v
				changed = true
			}
		}
		if changed {
			_ = m.encryptCredsLocked(p)
		}
	}
	if changed {
		_ = m.saveStateLocked()
	}
}

func parseINI(text string) map[string]map[string]string {
	out := map[string]map[string]string{}
	var cur map[string]string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			cur = map[string]string{}
			out[strings.Trim(line, "[]")] = cur
			continue
		}
		if cur == nil {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			cur[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

// --- OAuth (Google Drive / OneDrive / Dropbox) ---

type oauthPending struct {
	Type         string
	Name         string
	ClientID     string
	ClientSecret string
	RedirectURI  string
	Temporary    bool
	Expires      time.Time
}

type oauthService struct {
	AuthURL  string
	TokenURL string
	Scope    string
	Extra    map[string]string
}

var oauthServices = map[string]oauthService{
	"drive": {
		AuthURL:  "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL: "https://oauth2.googleapis.com/token",
		Scope:    "https://www.googleapis.com/auth/drive",
		Extra:    map[string]string{"access_type": "offline", "prompt": "consent"},
	},
	"onedrive": {
		AuthURL:  "https://login.microsoftonline.com/common/oauth2/v2.0/authorize",
		TokenURL: "https://login.microsoftonline.com/common/oauth2/v2.0/token",
		Scope:    "Files.ReadWrite offline_access",
	},
	"dropbox": {
		AuthURL:  "https://www.dropbox.com/oauth2/authorize",
		TokenURL: "https://api.dropboxapi.com/oauth2/token",
		Extra:    map[string]string{"token_access_type": "offline"},
	},
}

// OAuthStart registra um fluxo pendente e devolve a URL de autorização.
// client_id/secret são do admin (criados por ele no provedor); ficam só
// em memória até o callback, depois cifrados com a senha do cofre.
func (m *Manager) OAuthStart(typ, name, clientID, clientSecret, redirectURI string, temporary bool) (string, error) {
	svc, ok := oauthServices[typ]
	if !ok {
		return "", fmt.Errorf("OAuth não suportado pra %s", typ)
	}
	if strings.TrimSpace(name) == "" || clientID == "" || clientSecret == "" {
		return "", errors.New("nome, client_id e client_secret são obrigatórios")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.unlocked || m.adopted {
		return "", errors.New("desbloqueie o cofre com a senha pra conectar provedores")
	}
	stateBytes := make([]byte, 24)
	if _, err := io.ReadFull(rand.Reader, stateBytes); err != nil {
		return "", err
	}
	state := fmt.Sprintf("%x", stateBytes)
	// Limpa pendentes vencidos.
	for k, v := range m.oauthPending {
		if time.Now().After(v.Expires) {
			delete(m.oauthPending, k)
		}
	}
	m.oauthPending[state] = &oauthPending{
		Type: typ, Name: strings.TrimSpace(name), ClientID: clientID,
		ClientSecret: clientSecret, RedirectURI: redirectURI, Temporary: temporary,
		Expires: time.Now().Add(10 * time.Minute),
	}
	q := url.Values{
		"client_id":     {clientID},
		"redirect_uri":  {redirectURI},
		"response_type": {"code"},
		"state":         {state},
	}
	if svc.Scope != "" {
		q.Set("scope", svc.Scope)
	}
	for k, v := range svc.Extra {
		q.Set(k, v)
	}
	return svc.AuthURL + "?" + q.Encode(), nil
}

// OAuthCallback troca o code por token e cria o provedor (crypt desligado:
// é origem de leitura; a cifra acontece no destino da importação).
func (m *Manager) OAuthCallback(state, code string) (*Provider, error) {
	m.mu.Lock()
	pending, ok := m.oauthPending[state]
	if ok {
		delete(m.oauthPending, state)
	}
	m.mu.Unlock()
	if !ok || time.Now().After(pending.Expires) {
		return nil, errors.New("fluxo OAuth expirado ou inválido; tente conectar de novo")
	}
	svc := oauthServices[pending.Type]
	form := url.Values{
		"code":          {code},
		"client_id":     {pending.ClientID},
		"client_secret": {pending.ClientSecret},
		"redirect_uri":  {pending.RedirectURI},
		"grant_type":    {"authorization_code"},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, svc.TokenURL,
		strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("troca de token falhou (%d): %s", resp.StatusCode, sanitize(string(body)))
	}
	var tok struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &tok); err != nil || tok.AccessToken == "" {
		return nil, errors.New("resposta de token inválida")
	}
	tokenJSON, _ := json.Marshal(map[string]string{
		"access_token":  tok.AccessToken,
		"token_type":    tok.TokenType,
		"refresh_token": tok.RefreshToken,
		"expiry":        time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second).Format(time.RFC3339),
	})
	fields := map[string]string{
		"clientId": pending.ClientID, "clientSecret": pending.ClientSecret,
		"token": string(tokenJSON),
	}
	if pending.Type == "onedrive" {
		driveID, driveType, err := fetchOneDriveID(ctx, tok.AccessToken)
		if err != nil {
			return nil, err
		}
		fields["driveId"] = driveID
		fields["driveType"] = driveType
	}
	return m.AddProviderTemporary(pending.Name, pending.Type, false, fields, pending.Temporary)
}

func fetchOneDriveID(ctx context.Context, accessToken string) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		"https://graph.microsoft.com/v1.0/me/drive", nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("OneDrive: buscar drive falhou (%d)", resp.StatusCode)
	}
	var drive struct {
		ID        string `json:"id"`
		DriveType string `json:"driveType"`
	}
	if err := json.Unmarshal(body, &drive); err != nil || drive.ID == "" {
		return "", "", errors.New("OneDrive: drive não identificado")
	}
	if drive.DriveType == "" {
		drive.DriveType = "personal"
	}
	return drive.ID, drive.DriveType, nil
}
