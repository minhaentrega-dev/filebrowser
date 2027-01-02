package vault

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeRclone cria um script que finge ser o rclone: "lsd" sempre ok,
// "mount" cria o marcador .minhanuvem-mounted e fica vivo.
func fakeRclone(t *testing.T, dir string) string {
	t.Helper()
	script := filepath.Join(dir, "rclone-fake")
	content := `#!/bin/sh
# args: --config X <cmd> ...
shift 2
cmd="$1"; shift
# resolve remote:caminho -> caminho local (vault/*-crypt = cofre bruto)
resolve() {
  case "$1" in
    vault:*) echo "` + dir + `/vault-raw/${1#vault:}" ;;
    *-crypt:*) echo "` + dir + `/vault-raw/${1#*-crypt:}" ;;
    *:/*) echo "${1#*:}" ;;
    *:*) echo "` + dir + `/remotes/${1%%:*}/${1#*:}" ;;
    *) echo "$1" ;;
  esac
}
case "$cmd" in
  lsd) echo "          -1 2027-01-01 00:00:00        -1 pasta"; exit 0 ;;
  lsjson)
    stat=0; target=""
    for a in "$@"; do
      case "$a" in
        --stat) stat=1 ;;
        --max-depth) ;;
        1) ;;
        *) target="$a" ;;
      esac
    done
    p=$(resolve "$target")
    if [ "$stat" = 1 ]; then
      if [ -d "$p" ]; then echo "{\"Name\":\"x\",\"Size\":-1,\"IsDir\":true}";
      elif [ -f "$p" ]; then sz=$(wc -c < "$p"); echo "{\"Name\":\"x\",\"Size\":$sz,\"IsDir\":false}";
      else echo "not found" >&2; exit 1; fi
      exit 0
    fi
    printf '['
    first=1
    for f in "$p"/*; do
      [ -e "$f" ] || continue
      name=$(basename "$f")
      if [ -d "$f" ]; then isdir=true; sz=-1; else isdir=false; sz=$(wc -c < "$f"); fi
      [ $first = 1 ] || printf ','
      first=0
      printf '{"Name":"%s","Size":%s,"IsDir":%s,"ModTime":"2027-01-01T00:00:00Z"}' "$name" "$sz" "$isdir"
    done
    printf ']'
    exit 0 ;;
  size)
    target=""
    for a in "$@"; do case "$a" in --json) ;; *) target="$a" ;; esac; done
    p=$(resolve "$target")
    if [ -f "$p" ]; then count=1; bytes=$(wc -c < "$p");
    else count=$(find "$p" -type f | wc -l); bytes=$(find "$p" -type f -exec wc -c {} + | tail -1 | awk '{print $1}'); fi
    echo "{\"count\":$count,\"bytes\":${bytes:-0}}"
    exit 0 ;;
  copy|copyto)
    src=""; dst=""; ignore=0
    for a in "$@"; do
      case "$a" in
        --ignore-existing) ignore=1 ;;
        --*) ;;
        *) if [ -z "$src" ]; then src="$a"; elif [ -z "$dst" ]; then dst="$a"; fi ;;
      esac
    done
    # pula valores de flags com argumento (--transfers 2 etc.): src/dst sao os que contem :
    sp=$(resolve "$src"); dp=$(resolve "$dst")
    echo "Transferred:   	  10 B / 10 B, 100%, 10 B/s, ETA 0s" >&2
    echo "Transferred:            1 / 1, 100%" >&2
    if [ "$cmd" = copyto ]; then
      mkdir -p "$(dirname "$dp")"
      if [ $ignore = 1 ] && [ -e "$dp" ]; then exit 0; fi
      cp "$sp" "$dp"
    else
      mkdir -p "$dp"
      if [ $ignore = 1 ]; then cp -rn "$sp"/. "$dp"/ 2>/dev/null || true; else cp -r "$sp"/. "$dp"/; fi
    fi
    exit 0 ;;
  deletefile|purge)
    p=$(resolve "$1")
    rm -rf "$p"
    exit 0 ;;
  mount)
    remote="$1"; mp="$2"
    mkdir -p "$mp"
    touch "$mp/.minhanuvem-mounted"
    trap 'rm -f "$mp/.minhanuvem-mounted"; exit 0' TERM INT
    while true; do sleep 1; done
    ;;
esac
exit 0
`
	if err := os.WriteFile(script, []byte(content), 0755); err != nil {
		t.Fatal(err)
	}
	return script
}

func setupManager(t *testing.T) (*Manager, string) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "drive")
	runDir := filepath.Join(dir, "run")
	os.MkdirAll(root, 0700)
	mountpointChecker = func(path string) bool {
		_, err := os.Stat(filepath.Join(path, ".minhanuvem-mounted"))
		return err == nil
	}
	t.Cleanup(func() { mountpointChecker = nil })

	// Estado prévio: verificador pra senha "certa" + provedor principal
	// com rawConfig cifrado.
	salt := []byte("0123456789abcdef")
	kek := deriveKEK("certa", salt)
	verifier, err := encryptWith(kek, []byte(verifierPlain))
	if err != nil {
		t.Fatal(err)
	}
	primary := &Provider{
		ID: "principal", Name: "Storage Box", Slug: "storage-box",
		Type: "storagebox", Primary: true, Enabled: true, Crypt: true,
		Fields: map[string]string{"rawConfig": "[storagebox]\ntype = sftp\nhost = exemplo\n"},
	}
	mgr, err := New(Config{
		Root: root, StatePath: filepath.Join(dir, "state.json"),
		RunDir: runDir, RcloneBin: fakeRclone(t, dir),
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr.kek = kek
	if err := mgr.encryptCredsLocked(primary); err != nil {
		t.Fatal(err)
	}
	mgr.kek = nil
	primary.Fields = map[string]string{}
	mgr.st = &state{
		Salt:            base64.StdEncoding.EncodeToString(salt),
		Verifier:        verifier,
		AutoLockMinutes: 30,
		Providers:       []*Provider{primary},
	}
	if err := mgr.saveStateLocked(); err != nil {
		t.Fatal(err)
	}
	return mgr, dir
}

func TestUnlockWrongAndRightPassword(t *testing.T) {
	mgr, dir := setupManager(t)
	if err := mgr.Unlock("errada"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("senha errada: esperava ErrWrongPassword, veio %v", err)
	}
	if mgr.Status(true).Unlocked {
		t.Fatal("não devia estar desbloqueado")
	}
	if err := mgr.Unlock("certa"); err != nil {
		t.Fatalf("unlock: %v", err)
	}
	st := mgr.Status(true)
	if !st.Unlocked || !st.Mounted {
		t.Fatalf("status após unlock: %+v", st)
	}
	// Config só em tmpfs (runDir), 0600.
	info, err := os.Stat(filepath.Join(dir, "run", "rclone.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("config perm %v, esperava 0600", info.Mode().Perm())
	}
	// Estado em disco não contém segredo em claro.
	stateBytes, _ := os.ReadFile(filepath.Join(dir, "state.json"))
	if strings.Contains(string(stateBytes), "exemplo") || strings.Contains(string(stateBytes), "certa") {
		t.Fatal("estado vazou segredo em claro")
	}
	mgr.Lock()
	st = mgr.Status(true)
	if st.Unlocked {
		t.Fatal("devia estar trancado")
	}
	if _, err := os.Stat(filepath.Join(dir, "run", "rclone.conf")); !os.IsNotExist(err) {
		t.Fatal("config devia ter sido apagada ao trancar")
	}
}

func TestAddAndRemoveProvider(t *testing.T) {
	mgr, dir := setupManager(t)
	if _, err := mgr.AddProvider("Backup", "local", true, map[string]string{"path": "/tmp"}); err == nil {
		t.Fatal("adicionar trancado devia falhar")
	}
	if err := mgr.Unlock("certa"); err != nil {
		t.Fatal(err)
	}
	defer mgr.Lock()
	local := filepath.Join(dir, "local-src")
	os.MkdirAll(local, 0700)
	p, err := mgr.AddProvider("Meu Backup", "sftp", true, map[string]string{
		"host": "exemplo.com", "port": "22", "user": "u", "password": "segredo-sftp", "path": "pasta",
	})
	if err != nil {
		t.Fatalf("add provider: %v", err)
	}
	if p.Slug != "meu-backup" || p.Path() != "/meu-backup" {
		t.Fatalf("slug/path: %s %s", p.Slug, p.Path())
	}
	stateBytes, _ := os.ReadFile(filepath.Join(dir, "state.json"))
	if strings.Contains(string(stateBytes), "segredo-sftp") {
		t.Fatal("senha do provedor vazou em claro no estado")
	}
	if p.PublicFields()["password"] != "" {
		t.Fatal("campo secreto não pode voltar pra UI")
	}
	if err := mgr.RemoveProvider("principal"); !errors.Is(err, ErrPrimary) {
		t.Fatalf("remover principal: %v", err)
	}
	if err := mgr.RemoveProvider(p.ID); err != nil {
		t.Fatalf("remover provedor: %v", err)
	}
	if len(mgr.Providers()) != 1 {
		t.Fatal("provedor devia ter sido desconectado")
	}
}

func TestAutoLockSettingsValidation(t *testing.T) {
	mgr, _ := setupManager(t)
	if err := mgr.SetAutoLockMinutes(-1); err == nil {
		t.Fatal("negativo devia falhar")
	}
	if err := mgr.SetAutoLockMinutes(0); err != nil {
		t.Fatal(err)
	}
	if mgr.Status(true).AutoLockMinutes != 0 {
		t.Fatal("auto-lock 0 (nunca) devia persistir")
	}
}

func TestCryptPasswordFromRaw(t *testing.T) {
	obs, err := obscurePassword("minha-senha-do-cofre")
	if err != nil {
		t.Fatal(err)
	}
	raw := "[storagebox]\ntype = sftp\npass = xyz\n\n[vault]\ntype = crypt\npassword = " + obs + "\n"
	pw, ok := cryptPasswordFromRaw(raw)
	if !ok || pw != "minha-senha-do-cofre" {
		t.Fatalf("pw=%q ok=%v", pw, ok)
	}
	if _, ok := cryptPasswordFromRaw("[storagebox]\ntype = local\n"); ok {
		t.Fatal("sem [vault] deveria retornar ok=false")
	}
}

// Regressão 1.7.2: após restart, montagem adotada sem senha/chave fazia
// salvar origem SFTP quebrar com "crypto/aes: invalid key size 0".
// Agora: NeedsKey, ação devolve ErrKeyRequired (UI pede a senha),
// senha errada é ErrWrongPassword e, com a certa, salva normal.
func TestAdoptedMountNeedsKey(t *testing.T) {
	mgr, dir := setupManager(t)
	if err := mgr.Unlock("certa"); err != nil {
		t.Fatal(err)
	}
	// Simula restart do serviço: novo Manager, mesma montagem viva e
	// config em tmpfs, senha/chave fora da memória.
	mgr2, err := New(Config{
		Root: filepath.Join(dir, "drive"), StatePath: filepath.Join(dir, "state.json"),
		RunDir: filepath.Join(dir, "run"), RcloneBin: fakeRclone(t, dir),
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr2.Start()
	if !mgr2.NeedsKey() {
		t.Fatal("montagem adotada devia precisar da chave")
	}
	fields := map[string]string{
		"host": "u123.your-storagebox.de", "port": "23", "user": "u123", "password": "segredo",
	}
	if _, err := mgr2.AddProviderTemporary("Origem", "sftp", false, fields, true); !errors.Is(err, ErrKeyRequired) {
		t.Fatalf("salvar sem chave: esperava ErrKeyRequired, veio %v", err)
	}
	if err := mgr2.TestProvider(&Provider{Name: "Origem", Type: "sftp", Fields: fields}); !errors.Is(err, ErrKeyRequired) {
		t.Fatalf("testar sem chave: esperava ErrKeyRequired, veio %v", err)
	}
	if err := mgr2.Unlock("errada"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("senha errada: esperava ErrWrongPassword, veio %v", err)
	}
	if err := mgr2.Unlock("certa"); err != nil {
		t.Fatalf("unlock adotado: %v", err)
	}
	if mgr2.NeedsKey() {
		t.Fatal("depois do unlock não devia precisar da chave")
	}
	p, err := mgr2.AddProviderTemporary("Origem", "sftp", false, fields, true)
	if err != nil {
		t.Fatalf("salvar após senha: %v", err)
	}
	if p == nil || !p.Temporary {
		t.Fatalf("provedor temporário não salvo: %+v", p)
	}
	mgr2.Lock()
}
