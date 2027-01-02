package fbhttp

import (
	"encoding/json"
	"errors"
	"fmt"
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

// providerFields aceita valores texto ou número no JSON (ex.: porta do
// SFTP vindo de input type="number" chega como 23, não "23") e normaliza
// tudo pra texto, que é o formato interno dos campos de provedor.
type providerFields map[string]string

func (f *providerFields) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	out := providerFields{}
	for k, v := range raw {
		var text string
		if err := json.Unmarshal(v, &text); err == nil {
			out[k] = text
			continue
		}
		var num json.Number
		if err := json.Unmarshal(v, &num); err == nil {
			out[k] = num.String()
			continue
		}
		var flag bool
		if err := json.Unmarshal(v, &flag); err == nil {
			out[k] = strconv.FormatBool(flag)
			continue
		}
		if string(v) == "null" {
			continue
		}
		return fmt.Errorf("campo %q com valor inválido", k)
	}
	*f = out
	return nil
}

// decodeVaultJSON lê o corpo e devolve motivo legível (sem ecoar valores,
// que podem ser segredo) em vez de 400 genérico.
func decodeVaultJSON(r *http.Request, dst interface{}) error {
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) && typeErr.Field != "" {
			return fmt.Errorf("campo %q com tipo inválido", typeErr.Field)
		}
		return errors.New("corpo da requisição inválido")
	}
	return nil
}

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

// vaultErrStatus: chave ausente (montagem adotada pós-restart) vira 428,
// pra UI pedir a senha do cofre e repetir a ação. Nunca erro interno cru.
func vaultErrStatus(err error) int {
	if errors.Is(err, vault.ErrKeyRequired) {
		return http.StatusPreconditionRequired
	}
	if errors.Is(err, vault.ErrNotFound) {
		return http.StatusNotFound
	}
	return http.StatusBadRequest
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
		if err := decodeVaultJSON(r, &req); err != nil {
			return http.StatusBadRequest, err
		}
		if req.Password == "" {
			return http.StatusBadRequest, errors.New("senha é obrigatória")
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
		if err := decodeVaultJSON(r, &req); err != nil {
			return http.StatusBadRequest, err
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
	Name      string         `json:"name"`
	Type      string         `json:"type"`
	Crypt     bool           `json:"crypt"`
	Enabled   *bool          `json:"enabled"`
	Temporary bool           `json:"temporary"`
	Fields    providerFields `json:"fields"`
	ID        string         `json:"id"`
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
		if err := decodeVaultJSON(r, &req); err != nil {
			return http.StatusBadRequest, err
		}
		p, err := mgr.AddProviderTemporary(req.Name, req.Type, req.Crypt, map[string]string(req.Fields), req.Temporary)
		if err != nil {
			return vaultErrStatus(err), err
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
		if err := decodeVaultJSON(r, &req); err != nil {
			return http.StatusBadRequest, err
		}
		enabled := true
		if req.Enabled != nil {
			enabled = *req.Enabled
		}
		p, err := mgr.UpdateProvider(mux.Vars(r)["id"], req.Name, req.Crypt, enabled, map[string]string(req.Fields))
		if err != nil {
			return vaultErrStatus(err), err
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
		if err := decodeVaultJSON(r, &req); err != nil {
			return http.StatusBadRequest, err
		}
		p := &vault.Provider{Name: req.Name, Type: req.Type, Crypt: req.Crypt, Fields: map[string]string(req.Fields)}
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
			if errors.Is(err, vault.ErrKeyRequired) {
				return http.StatusPreconditionRequired, err
			}
			return renderJSON(w, r, map[string]interface{}{"ok": false, "error": err.Error()})
		}
		return renderJSON(w, r, map[string]interface{}{"ok": true})
	})
}
