package fbhttp

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/filebrowser/filebrowser/v2/users"
	"github.com/filebrowser/filebrowser/v2/vault"
)

func TestVaultUnlockAdminOnlyAndRateLimit(t *testing.T) {
	scope := t.TempDir()
	adminPerm := users.Permissions{Admin: true}
	userPerm := users.Permissions{}
	st := scopedUserStorage(t, scope, userPerm, []byte("test-signing-key"))
	stAdmin := scopedUserStorage(t, scope, adminPerm, []byte("test-signing-key"))

	mgr, err := vault.New(vault.Config{
		Root:      scope,
		StatePath: filepath.Join(scope, "state.json"),
		RunDir:    filepath.Join(scope, "run"),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Não-admin não desbloqueia nem lista provedores.
	rec := trashReq(t, st, vaultUnlockHandler(mgr), userPerm, http.MethodPost, "/api/vault/unlock", `{"password":"x"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unlock não-admin: %d", rec.Code)
	}
	rec = trashReq(t, st, vaultProvidersListHandler(mgr), userPerm, http.MethodGet, "/api/vault/providers", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("providers não-admin: %d", rec.Code)
	}
	// Status é visível pra qualquer logado (tela de cofre trancado).
	rec = trashReq(t, st, vaultStatusHandler(mgr), userPerm, http.MethodGet, "/api/vault/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status: %d %s", rec.Code, rec.Body)
	}

	// Rate-limit: 5 senhas erradas do admin, a 6ª é 429.
	vaultUnlockLimiter = newLoginRateLimiter(5, 60000000000)
	for i := 0; i < 5; i++ {
		rec = trashReq(t, stAdmin, vaultUnlockHandler(mgr), adminPerm, http.MethodPost, "/api/vault/unlock", `{"password":"errada"}`)
		if rec.Code == http.StatusTooManyRequests {
			t.Fatalf("limitou cedo demais na tentativa %d", i+1)
		}
	}
	rec = trashReq(t, stAdmin, vaultUnlockHandler(mgr), adminPerm, http.MethodPost, "/api/vault/unlock", `{"password":"errada"}`)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("esperava 429, veio %d %s", rec.Code, rec.Body)
	}
}

// Regressão 1.7.1: formulário SFTP mandava a porta como número (23) e o
// decode em map[string]string falhava com 400 genérico, sem motivo.
// Porta número ou texto tem que passar do decode (aqui o cofre está
// trancado, então o erro esperado é o motivo legível do cofre, e o
// corpo nunca é só "400 Bad Request").
func TestVaultProviderSFTPNumericPort(t *testing.T) {
	scope := t.TempDir()
	adminPerm := users.Permissions{Admin: true}
	st := scopedUserStorage(t, scope, adminPerm, []byte("test-signing-key"))
	mgr, err := vault.New(vault.Config{
		Root:      scope,
		StatePath: filepath.Join(scope, "state.json"),
		RunDir:    filepath.Join(scope, "run"),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, port := range []string{"23", `"23"`} {
		body := `{"name":"Origem","type":"sftp","crypt":true,"temporary":true,` +
			`"fields":{"host":"u123.your-storagebox.de","port":` + port +
			`,"user":"u123","password":"segredo-teste"}}`
		rec := trashReq(t, st, vaultProviderCreateHandler(mgr), adminPerm, http.MethodPost, "/api/vault/providers", body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "desbloqueie o cofre") {
			t.Fatalf("create porta %s: %d %s", port, rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "segredo-teste") {
			t.Fatalf("erro vazou segredo: %s", rec.Body)
		}
		rec = trashReq(t, st, vaultProviderTestHandler(mgr), adminPerm, http.MethodPost, "/api/vault/providers/test", body)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":false`) ||
			!strings.Contains(rec.Body.String(), "desbloqueie o cofre") {
			t.Fatalf("test porta %s: %d %s", port, rec.Code, rec.Body)
		}
	}
	// Corpo inválido também devolve motivo, não 400 genérico.
	rec := trashReq(t, st, vaultProviderCreateHandler(mgr), adminPerm, http.MethodPost, "/api/vault/providers", `{"name":123}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "inválido") {
		t.Fatalf("corpo inválido: %d %s", rec.Code, rec.Body)
	}
}
