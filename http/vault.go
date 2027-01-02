package fbhttp

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gorilla/mux"

	"github.com/filebrowser/filebrowser/v2/vault"
)

// Gerenciamento do cofre pelo painel: desbloquear/trancar a montagem e
// conectar provedores de armazenamento. Tudo admin-only, exceto o status
// (a tela de cofre trancado aparece pra qualquer usuário logado).

var vaultUnlockLimiter = newLoginRateLimiter(5, time.Minute)

// activeVault é o gerenciador do cofre quando ligado (nil = desligado).
var activeVault *vault.Manager

// isProtectedMountPath diz se o caminho é a pasta de um provedor
// conectado (ponto de montagem): não pode ser apagada/movida/renomeada
// pela listagem — desconecta-se em Configurações > Cofre e provedores.
func isProtectedMountPath(path string) bool {
	if activeVault == nil {
		return false
	}
	for _, protected := range activeVault.ProtectedPaths() {
		if path == protected {
			return true
		}
	}
	return false
}

func vaultStatusHandler(mgr *vault.Manager) handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if mgr == nil {
			return renderJSON(w, r, vault.Status{Enabled: false, Providers: []vault.ProviderStatus{}, Events: []vault.Event{}})
		}
		return renderJSON(w, r, mgr.Status(d.user.Perm.Admin))
	})
}

func vaultUnlockHandler(mgr *vault.Manager) handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if mgr == nil {
			return http.StatusNotFound, nil
		}
		if !d.user.Perm.Admin {
			return http.StatusForbidden, nil
		}
		ip := clientIP(r)
		if limited, wait := vaultUnlockLimiter.retryAfter(ip); limited {
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())))
			return http.StatusTooManyRequests, nil
		}
		var req struct {
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Password == "" {
			return http.StatusBadRequest, nil
		}
		// A senha nunca é logada nem devolvida.
		if err := mgr.Unlock(req.Password); err != nil {
			vaultUnlockLimiter.recordFailure(ip)
			if errors.Is(err, vault.ErrWrongPassword) {
				return http.StatusForbidden, err
			}
			return http.StatusInternalServerError, err
		}
		vaultUnlockLimiter.recordSuccess(ip)
		return renderJSON(w, r, mgr.Status(true))
	})
}

func vaultLockHandler(mgr *vault.Manager) handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if mgr == nil {
			return http.StatusNotFound, nil
		}
		if !d.user.Perm.Admin {
			return http.StatusForbidden, nil
		}
		mgr.Lock()
		return renderJSON(w, r, mgr.Status(true))
	})
}

func vaultRemountHandler(mgr *vault.Manager) handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if mgr == nil {
			return http.StatusNotFound, nil
		}
		if !d.user.Perm.Admin {
			return http.StatusForbidden, nil
		}
		if err := mgr.Remount(); err != nil {
			return http.StatusInternalServerError, err
		}
		return renderJSON(w, r, mgr.Status(true))
	})
}

func vaultSettingsHandler(mgr *vault.Manager) handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if mgr == nil {
			return http.StatusNotFound, nil
		}
		if !d.user.Perm.Admin {
			return http.StatusForbidden, nil
		}
		var req struct {
			AutoLockMinutes int `json:"autoLockMinutes"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return http.StatusBadRequest, nil
		}
		if err := mgr.SetAutoLockMinutes(req.AutoLockMinutes); err != nil {
			return http.StatusBadRequest, err
		}
		return renderJSON(w, r, mgr.Status(true))
	})
}

type providerJSON struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Slug      string            `json:"slug"`
	Type      string            `json:"type"`
	Primary   bool              `json:"primary"`
	Enabled   bool              `json:"enabled"`
	Crypt     bool              `json:"crypt"`
	Mounted   bool              `json:"mounted"`
	Path      string            `json:"path"`
	Temporary bool              `json:"temporary,omitempty"`
	Fields    map[string]string `json:"fields"`
	HasSecret bool              `json:"hasSecret"`
}

func toProviderJSON(mgr *vault.Manager, p *vault.Provider) providerJSON {
	mounted := false
	for _, ps := range mgr.Status(true).Providers {
		if ps.ID == p.ID {
			mounted = ps.Mounted
		}
	}
	return providerJSON{
		ID: p.ID, Name: p.Name, Slug: p.Slug, Type: p.Type, Primary: p.Primary,
		Enabled: p.Enabled, Crypt: p.Crypt, Mounted: mounted, Path: p.Path(),
		Temporary: p.Temporary, Fields: p.PublicFields(), HasSecret: p.HasSecret(),
	}
}

func vaultProvidersListHandler(mgr *vault.Manager) handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if mgr == nil {
			return http.StatusNotFound, nil
		}
		if !d.user.Perm.Admin {
			return http.StatusForbidden, nil
		}
		out := []providerJSON{}
		for _, p := range mgr.Providers() {
			out = append(out, toProviderJSON(mgr, p))
		}
		return renderJSON(w, r, out)
	})
}

type providerRequest struct {
	Name      string            `json:"name"`
	Type      string            `json:"type"`
	Crypt     bool              `json:"crypt"`
	Enabled   *bool             `json:"enabled"`
	Temporary bool              `json:"temporary"`
	Fields    map[string]string `json:"fields"`
	ID        string            `json:"id"`
}

func vaultProviderCreateHandler(mgr *vault.Manager) handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if mgr == nil {
			return http.StatusNotFound, nil
		}
		if !d.user.Perm.Admin {
			return http.StatusForbidden, nil
		}
		var req providerRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return http.StatusBadRequest, nil
		}
		p, err := mgr.AddProviderTemporary(req.Name, req.Type, req.Crypt, req.Fields, req.Temporary)
		if err != nil {
			return http.StatusBadRequest, err
		}
		return renderJSON(w, r, toProviderJSON(mgr, p))
	})
}

func vaultProviderUpdateHandler(mgr *vault.Manager) handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if mgr == nil {
			return http.StatusNotFound, nil
		}
		if !d.user.Perm.Admin {
			return http.StatusForbidden, nil
		}
		var req providerRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return http.StatusBadRequest, nil
		}
		enabled := true
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		p, err := mgr.UpdateProvider(mux.Vars(r)["id"], req.Name, req.Crypt, enabled, req.Fields)
		if err != nil {
			if errors.Is(err, vault.ErrNotFound) {
				return http.StatusNotFound, err
			}
			return http.StatusBadRequest, err
		}
		return renderJSON(w, r, toProviderJSON(mgr, p))
	})
}

func vaultProviderDeleteHandler(mgr *vault.Manager) handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if mgr == nil {
			return http.StatusNotFound, nil
		}
		if !d.user.Perm.Admin {
			return http.StatusForbidden, nil
		}
		if err := mgr.RemoveProvider(mux.Vars(r)["id"]); err != nil {
			if errors.Is(err, vault.ErrNotFound) {
				return http.StatusNotFound, err
			}
			return http.StatusBadRequest, err
		}
		return http.StatusNoContent, nil
	})
}

func vaultProviderTestHandler(mgr *vault.Manager) handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if mgr == nil {
			return http.StatusNotFound, nil
		}
		if !d.user.Perm.Admin {
			return http.StatusForbidden, nil
		}
		var req providerRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return http.StatusBadRequest, nil
		}
		p := &vault.Provider{Name: req.Name, Type: req.Type, Crypt: req.Crypt, Fields: req.Fields}
		if req.ID != "" {
			found := false
			for _, cand := range mgr.Providers() {
				if cand.ID == req.ID {
					p = cand
					found = true
				}
			}
			if !found {
				return http.StatusNotFound, vault.ErrNotFound
			}
		}
		if err := mgr.TestProvider(p); err != nil {
			return renderJSON(w, r, map[string]interface{}{"ok": false, "error": err.Error()})
		}
		return renderJSON(w, r, map[string]interface{}{"ok": true})
	})
}
