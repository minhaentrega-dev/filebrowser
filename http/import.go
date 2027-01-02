package fbhttp

// Importação de arquivos de outros armazenamentos (Storage Box, S3,
// WebDAV, Google Drive, OneDrive, Dropbox, iCloud) direto pro cofre,
// servidor→servidor, como job em segundo plano. Só admin. O destino é
// sempre cifrado (ver vault.RunImport). Copiar mantém a origem;
// mover apaga da origem só após copiar e verificar no destino.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/gorilla/mux"

	"github.com/filebrowser/filebrowser/v2/jobs"
	"github.com/filebrowser/filebrowser/v2/vault"
)

func (m *jobManager) importBrowseHandler() handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if m.vaultMgr == nil {
			return http.StatusNotFound, nil
		}
		if !d.user.Perm.Admin {
			return http.StatusForbidden, nil
		}
		var req struct {
			ProviderID string `json:"providerId"`
			Path       string `json:"path"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return http.StatusBadRequest, err
		}
		entries, err := m.vaultMgr.Browse(req.ProviderID, req.Path)
		if err != nil {
			if errors.Is(err, vault.ErrLocked) {
				return http.StatusServiceUnavailable, err
			}
			if errors.Is(err, vault.ErrNotFound) {
				return http.StatusNotFound, err
			}
			return http.StatusBadRequest, err
		}
		if entries == nil {
			entries = []vault.ImportEntry{}
		}
		return renderJSON(w, r, map[string]interface{}{
			"path": req.Path, "entries": entries,
		})
	})
}

func (m *jobManager) importEstimateHandler() handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if m.vaultMgr == nil {
			return http.StatusNotFound, nil
		}
		if !d.user.Perm.Admin {
			return http.StatusForbidden, nil
		}
		var req struct {
			ProviderID string   `json:"providerId"`
			Paths      []string `json:"paths"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return http.StatusBadRequest, err
		}
		est, err := m.vaultMgr.Estimate(req.ProviderID, req.Paths)
		if err != nil {
			if errors.Is(err, vault.ErrLocked) {
				return http.StatusServiceUnavailable, err
			}
			return http.StatusBadRequest, err
		}
		return renderJSON(w, r, est)
	})
}

var bwLimitHTTPRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?[kKmMgG]?$`)

func (m *jobManager) importCreateHandler() handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if m.vaultMgr == nil || m.store.Jobs == nil {
			return http.StatusNotFound, nil
		}
		if !d.user.Perm.Admin {
			return http.StatusForbidden, nil
		}
		var req struct {
			ProviderID string   `json:"providerId"`
			Paths      []string `json:"paths"`
			Dest       string   `json:"dest"`
			Overwrite  bool     `json:"overwrite"`
			BwLimit    string   `json:"bwlimit"`
			Move       bool     `json:"move"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			return http.StatusBadRequest, err
		}
		if len(req.Paths) == 0 || len(req.Paths) > 1000 {
			return http.StatusBadRequest, errors.New("selecione ao menos um arquivo/pasta")
		}
		for _, p := range req.Paths {
			for _, seg := range strings.Split(p, "/") {
				if seg == ".." {
					return http.StatusBadRequest, errors.New("caminho inválido na origem")
				}
			}
		}
		if req.BwLimit != "" && !bwLimitHTTPRe.MatchString(req.BwLimit) {
			return http.StatusBadRequest, errors.New("limite de banda inválido (ex.: 5M)")
		}
		dest := slashClean(req.Dest)
		if dest == "" {
			dest = "/Importados"
		}
		if isTrashPath(dest) || !d.Check(dest) {
			return http.StatusForbidden, errors.New("destino não permitido")
		}
		// Criptografia obrigatória no destino, sem exceção.
		if err := m.vaultMgr.ValidateImportDest(dest); err != nil {
			return http.StatusBadRequest, err
		}
		if m.vaultMgr.NeedsKey() {
			return http.StatusPreconditionRequired, vault.ErrKeyRequired
		}
		var sourceName string
		for _, p := range m.vaultMgr.Providers() {
			if p.ID == req.ProviderID {
				if p.Primary {
					return http.StatusBadRequest, vault.ErrPrimarySource
				}
				sourceName = p.Name
			}
		}
		if sourceName == "" {
			return http.StatusNotFound, vault.ErrNotFound
		}
		if !m.vaultMgr.Status(false).Unlocked {
			return http.StatusServiceUnavailable, vault.ErrLocked
		}

		items := make([]jobs.Item, 0, len(req.Paths))
		for _, p := range req.Paths {
			items = append(items, jobs.Item{Src: p, Dst: dest, Status: jobs.StatusPending})
		}
		idBytes := make([]byte, 8)
		if _, err := rand.Read(idBytes); err != nil {
			return http.StatusInternalServerError, err
		}
		now := time.Now().Unix()
		job := &jobs.Job{
			ID: hex.EncodeToString(idBytes), UserID: d.user.ID,
			Action: jobs.ActionImport, Status: jobs.StatusPending,
			Items: items, CreatedAt: now, UpdatedAt: now,
			ProviderID: req.ProviderID, SourceName: sourceName,
			Dest: dest, Overwrite: req.Overwrite, BwLimit: req.BwLimit, Move: req.Move,
		}
		job.Recount()
		if err := m.store.Jobs.Save(job); err != nil {
			return http.StatusInternalServerError, err
		}
		m.launch(job.ID)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusAccepted)
		return 0, json.NewEncoder(w).Encode(job)
	})
}

// runImport executa um job de importação. Cofre trancado = pausa
// (pending + nota), retomado no desbloqueio pulando o que já copiou.
func (m *jobManager) runImport(job *jobs.Job) error {
	if m.vaultMgr == nil {
		job.Status = jobs.StatusError
		job.Note = "cofre não configurado"
		job.FinishedAt = time.Now().Unix()
		job.Recount()
		return m.store.Jobs.Save(job)
	}
	if !m.vaultMgr.Status(false).Unlocked {
		job.Status = jobs.StatusPending
		job.Note = "pausado: cofre trancado"
		job.SpeedBps = 0
		job.Recount()
		return m.store.Jobs.Save(job)
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	m.cancels[job.ID] = cancel
	delete(m.cancelled, job.ID)
	m.mu.Unlock()
	defer func() {
		cancel()
		m.mu.Lock()
		delete(m.cancels, job.ID)
		m.mu.Unlock()
	}()

	job.Status = jobs.StatusRunning
	job.Note = ""
	job.Recount()
	if err := m.store.Jobs.Save(job); err != nil {
		return err
	}

	paths := make([]string, len(job.Items))
	for i, it := range job.Items {
		paths[i] = it.Src
	}
	var lastSave time.Time
	onProgress := func(p vault.ImportProgress) {
		job.BytesTotal, job.BytesDone = p.BytesTotal, p.BytesDone
		job.FilesTotal, job.FilesDone, job.FilesSkipped = p.FilesTotal, p.FilesDone, p.FilesSkipped
		job.FilesDeleted = p.FilesDeleted
		job.SpeedBps, job.EtaSeconds = p.SpeedBps, p.EtaSeconds
		if time.Since(lastSave) > time.Second {
			lastSave = time.Now()
			job.Recount()
			_ = m.store.Jobs.Save(job)
		}
	}
	onItem := func(idx int, err error, deleted bool) {
		if idx < 0 || idx >= len(job.Items) {
			return
		}
		if err != nil {
			job.Items[idx].Status = jobs.StatusError
			job.Items[idx].Error = err.Error()
		} else {
			job.Items[idx].Status = jobs.StatusDone
			job.Items[idx].Error = ""
		}
		if deleted {
			job.Items[idx].Deleted = true
		}
		job.Recount()
		_ = m.store.Jobs.Save(job)
	}

	err := m.vaultMgr.RunImport(ctx, job.ID, vault.ImportSpec{
		ProviderID: job.ProviderID, Paths: paths, Dest: job.Dest,
		Overwrite: job.Overwrite, BwLimit: job.BwLimit, Move: job.Move,
	}, onProgress, onItem)

	job.SpeedBps = 0
	job.EtaSeconds = 0
	m.mu.Lock()
	wasCancelled := m.cancelled[job.ID]
	m.mu.Unlock()
	switch {
	case wasCancelled:
		job.Status = jobs.StatusCancelled
		job.Note = "cancelado"
		job.FinishedAt = time.Now().Unix()
	case errors.Is(err, vault.ErrLocked):
		job.Status = jobs.StatusPending
		job.Note = "pausado: cofre trancado"
	case err != nil:
		job.Status = jobs.StatusError
		job.Note = err.Error()
		job.FinishedAt = time.Now().Unix()
	default:
		job.Status = jobs.StatusDone
		job.Note = ""
		job.FinishedAt = time.Now().Unix()
	}
	if job.Move && job.FilesDeleted > 0 && job.Status == jobs.StatusDone {
		job.Note = fmt.Sprintf("movido: %d arquivo(s) apagados da origem após verificação", job.FilesDeleted)
	}
	job.Recount()
	if err := m.store.Jobs.Save(job); err != nil {
		return err
	}
	// Conexão temporária de origem: descartada ao fim do job (não no
	// pause por lock), se nenhum outro job ativo usa o mesmo provedor.
	if job.Status != jobs.StatusPending {
		m.discardTemporarySource(job)
	}
	m.cleanup(job.UserID)
	return nil
}

// discardTemporarySource remove o provedor de origem se ele foi criado
// inline como temporário e nenhum outro job pendente/rodando o usa.
func (m *jobManager) discardTemporarySource(job *jobs.Job) {
	if m.vaultMgr == nil || job.ProviderID == "" {
		return
	}
	var temporary bool
	for _, p := range m.vaultMgr.Providers() {
		if p.ID == job.ProviderID {
			temporary = p.Temporary
		}
	}
	if !temporary {
		return
	}
	if all, err := m.store.Jobs.ListByUser(job.UserID); err == nil {
		for _, other := range all {
			if other.ID != job.ID && other.Action == jobs.ActionImport &&
				other.ProviderID == job.ProviderID &&
				(other.Status == jobs.StatusPending || other.Status == jobs.StatusRunning) {
				return
			}
		}
	}
	_ = m.vaultMgr.RemoveProvider(job.ProviderID)
}

func (m *jobManager) cancelHandler() handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		job, err := m.store.Jobs.Get(mux.Vars(r)["id"])
		if err != nil || job.UserID != d.user.ID {
			return http.StatusNotFound, nil
		}
		if job.Status != jobs.StatusPending && job.Status != jobs.StatusRunning {
			return renderJSON(w, r, job)
		}
		m.mu.Lock()
		m.cancelled[job.ID] = true
		cancel, active := m.cancels[job.ID]
		m.mu.Unlock()
		if active && cancel != nil {
			cancel() // runImport marca cancelled ao sair
		} else {
			job.Status = jobs.StatusCancelled
			job.Note = "cancelado"
			job.FinishedAt = time.Now().Unix()
			job.Recount()
			_ = m.store.Jobs.Save(job)
		}
		job, _ = m.store.Jobs.Get(job.ID)
		return renderJSON(w, r, job)
	})
}

func (m *jobManager) retryHandler() handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		job, err := m.store.Jobs.Get(mux.Vars(r)["id"])
		if err != nil || job.UserID != d.user.ID {
			return http.StatusNotFound, nil
		}
		if job.Status != jobs.StatusError && job.Status != jobs.StatusCancelled {
			return renderJSON(w, r, job)
		}
		for i := range job.Items {
			if job.Items[i].Status == jobs.StatusError {
				job.Items[i].Status = jobs.StatusPending
				job.Items[i].Error = ""
			}
		}
		job.Status = jobs.StatusPending
		job.Note = ""
		job.FinishedAt = 0
		job.Recount()
		if err := m.store.Jobs.Save(job); err != nil {
			return http.StatusInternalServerError, err
		}
		m.launch(job.ID)
		return renderJSON(w, r, job)
	})
}

// --- OAuth ---

func oauthStartHandler(mgr *vault.Manager) handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if mgr == nil {
			return http.StatusNotFound, nil
		}
		if !d.user.Perm.Admin {
			return http.StatusForbidden, nil
		}
		var req struct {
			Type         string `json:"type"`
			Name         string `json:"name"`
			ClientID     string `json:"clientId"`
			ClientSecret string `json:"clientSecret"`
			Temporary    bool   `json:"temporary"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return http.StatusBadRequest, err
		}
		scheme := "https"
		if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
			scheme = proto
		} else if r.TLS == nil {
			scheme = "http"
		}
		redirectURI := scheme + "://" + r.Host + d.server.BaseURL + "/api/vault/oauth/callback"
		authURL, err := mgr.OAuthStart(req.Type, req.Name, req.ClientID, req.ClientSecret, redirectURI, req.Temporary)
		if err != nil {
			return vaultErrStatus(err), err
		}
		return renderJSON(w, r, map[string]string{"url": authURL, "redirectUri": redirectURI})
	})
}

// oauthCallbackHandler é a volta do provedor OAuth (sem JWT: quem valida
// é o state aleatório de uso único). Nunca loga code/token.
func oauthCallbackHandler(mgr *vault.Manager, baseURL string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if mgr == nil {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if errParam := q.Get("error"); errParam != "" {
			http.Redirect(w, r, baseURL+"/import?error="+url.QueryEscape(errParam), http.StatusFound)
			return
		}
		if _, err := mgr.OAuthCallback(q.Get("state"), q.Get("code")); err != nil {
			http.Redirect(w, r, baseURL+"/import?error="+url.QueryEscape(err.Error()), http.StatusFound)
			return
		}
		http.Redirect(w, r, baseURL+"/import?connected=1", http.StatusFound)
	}
}
