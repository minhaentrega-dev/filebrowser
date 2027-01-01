package fbhttp

import (
	"net/http"
	"path/filepath"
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
