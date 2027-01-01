package fbhttp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/gorilla/mux"

	fberrors "github.com/filebrowser/filebrowser/v2/errors"
	"github.com/filebrowser/filebrowser/v2/jobs"
	"github.com/filebrowser/filebrowser/v2/runner"
	"github.com/filebrowser/filebrowser/v2/settings"
	"github.com/filebrowser/filebrowser/v2/storage"
	"github.com/filebrowser/filebrowser/v2/vault"
)

// Operações em segundo plano: apagar/copiar/mover viram um job persistido
// (BoltDB) executado em goroutine no servidor. Fechar/recarregar a aba não
// interrompe nada; se o serviço reiniciar, jobs pendentes/em execução são
// retomados no boot (resume). Itens são idempotentes:
//   - delete de caminho já inexistente = ok;
//   - move/rename com src sumido e dst existente = ok (já tinha movido);
//   - copy retomado sobrescreve/completa o mesmo dst persistido (o sufixo
//     de versão é resolvido uma vez, na aceitação), sem duplicar lixo.

const (
	maxJobItems     = 10000
	keepFinished    = 50
	keepFinishedFor = 7 * 24 * time.Hour
)

type jobManager struct {
	store     *storage.Storage
	server    *settings.Server
	fileCache FileCache

	execMu sync.Mutex // serializa jobs: evita conflitos entre operações
	mu     sync.Mutex
	active map[string]bool
	// Importação: cancelamento e gerenciador do cofre.
	cancels   map[string]context.CancelFunc
	cancelled map[string]bool
	vaultMgr  *vault.Manager
	now       func() time.Time // relógio injetável (testes de retenção da lixeira)
}

func newJobManager(store *storage.Storage, server *settings.Server, fileCache FileCache) *jobManager {
	return &jobManager{store: store, server: server, fileCache: fileCache, active: map[string]bool{}, cancels: map[string]context.CancelFunc{}, cancelled: map[string]bool{}, now: time.Now}
}

func (m *jobManager) launch(id string) {
	m.mu.Lock()
	if m.active[id] {
		m.mu.Unlock()
		return
	}
	m.active[id] = true
	m.mu.Unlock()
	go func() {
		defer func() {
			m.mu.Lock()
			delete(m.active, id)
			m.mu.Unlock()
		}()
		m.execMu.Lock()
		defer m.execMu.Unlock()
		if err := m.run(id); err != nil {
			log.Printf("jobs: %s: %v", id, err)
		}
	}()
}

// resume retoma jobs não concluídos (boot do serviço).
func (m *jobManager) resume() {
	if m.store.Jobs == nil {
		return
	}
	pending, err := m.store.Jobs.ListUnfinished()
	if err != nil {
		log.Printf("jobs: resume: %v", err)
		return
	}
	for _, j := range pending {
		log.Printf("jobs: retomando %s (%s, %d/%d)", j.ID, j.Action, j.Done, j.Total)
		m.launch(j.ID)
	}
}

func (m *jobManager) cleanup(userID uint) {
	all, err := m.store.Jobs.ListByUser(userID)
	if err != nil {
		return
	}
	var finished []*jobs.Job
	for _, j := range all {
		if j.Status == jobs.StatusDone || j.Status == jobs.StatusError || j.Status == jobs.StatusCancelled {
			finished = append(finished, j)
		}
	}
	sort.Slice(finished, func(i, k int) bool { return finished[i].CreatedAt > finished[k].CreatedAt })
	cutoff := time.Now().Add(-keepFinishedFor).Unix()
	for i, j := range finished {
		if i >= keepFinished || (j.FinishedAt > 0 && j.FinishedAt < cutoff) {
			_ = m.store.Jobs.Delete(j.ID)
		}
	}
}

// buildData reconstrói user/settings como nas rotas (withUser), para o job
// rodar sem requisição e após restart.
func (m *jobManager) buildData(userID uint) (*data, error) {
	set, err := m.store.Settings.Get()
	if err != nil {
		return nil, err
	}
	user, err := m.store.Users.Get(m.server.Root, m.server.FollowExternalSymlinks, userID)
	if err != nil {
		return nil, err
	}
	return &data{
		Runner:   &runner.Runner{Enabled: m.server.EnableExec, Settings: set},
		settings: set,
		server:   m.server,
		store:    m.store,
		user:     user,
	}, nil
}

func (m *jobManager) run(id string) error {
	job, err := m.store.Jobs.Get(id)
	if err != nil {
		return err
	}
	if job.Status == jobs.StatusDone || job.Status == jobs.StatusError || job.Status == jobs.StatusCancelled {
		return nil
	}
	if job.Action == jobs.ActionImport {
		return m.runImport(job)
	}
	d, err := m.buildData(job.UserID)
	if err != nil {
		job.Status = jobs.StatusError
		job.FinishedAt = time.Now().Unix()
		for i := range job.Items {
			if job.Items[i].Status == jobs.StatusPending {
				job.Items[i].Status = jobs.StatusError
				job.Items[i].Error = err.Error()
			}
		}
		job.Recount()
		return m.store.Jobs.Save(job)
	}

	job.Status = jobs.StatusRunning
	job.Recount()
	if err := m.store.Jobs.Save(job); err != nil {
		return err
	}

	for i := range job.Items {
		it := &job.Items[i]
		if it.Status == jobs.StatusDone {
			continue
		}
		it.Status = jobs.StatusPending
		it.Error = ""
		it.Started = true
		job.Recount()
		_ = m.store.Jobs.Save(job) // progresso + Started antes de executar

		if err := m.executeItem(d, job.Action, it); err != nil {
			it.Status = jobs.StatusError
			it.Error = err.Error()
		} else {
			it.Status = jobs.StatusDone
		}
		job.Recount()
		if err := m.store.Jobs.Save(job); err != nil {
			return err
		}
	}

	job.Recount()
	if job.Failed > 0 {
		job.Status = jobs.StatusError
	} else {
		job.Status = jobs.StatusDone
	}
	job.FinishedAt = time.Now().Unix()
	job.Recount()
	if err := m.store.Jobs.Save(job); err != nil {
		return err
	}
	m.cleanup(job.UserID)
	return nil
}

// executeItem revalida (permissões/regras/symlink podem ter mudado desde a
// aceitação ou do restart) e executa um item com os mesmos hooks/limpezas
// das rotas síncronas.
func (m *jobManager) executeItem(d *data, action string, it *jobs.Item) error {
	src := slashClean(it.Src)
	_, srcErr := d.user.Fs.Stat(src)
	srcMissing := os.IsNotExist(srcErr)

	if srcMissing {
		switch action {
		case jobs.ActionDelete:
			if it.Permanent {
				// Conteúdo já sumiu: só limpa o metadado da lixeira.
				return m.permanentDelete(d, it.TrashID)
			}
			// Idempotente, mas permissão/regra continuam exigidas.
			if !d.user.Perm.Delete || src == "/" || !d.Check(src) {
				return fberrors.ErrPermissionDenied
			}
			return nil
		case jobs.ActionMove, jobs.ActionRename:
			dst := slashClean(it.Dst)
			if _, err := d.user.Fs.Stat(dst); err == nil {
				if !d.user.Perm.Rename || !d.Check(src) || !d.Check(dst) {
					return fberrors.ErrPermissionDenied
				}
				return nil // já movido antes da interrupção
			}
			return srcErr
		default: // copy sem origem não tem como completar
			return srcErr
		}
	}
	if srcErr != nil {
		return srcErr
	}

	// Exclusão definitiva da lixeira: caminho interno, fora das validações
	// normais (que bloqueiam a pasta da lixeira de propósito).
	if action == jobs.ActionDelete && it.Permanent {
		if src != trashItemPath(it.TrashID) {
			return fberrors.ErrPermissionDenied
		}
		return m.permanentDelete(d, it.TrashID)
	}

	if _, status, err := validateJobItem(d, action, *it, true); err != nil {
		_ = status
		return err
	}

	ctx := context.Background()
	switch action {
	case jobs.ActionDelete:
		// Apagar = mover para a lixeira (exclusão definitiva só pelo
		// expurgo ou pela tela da lixeira).
		if err := m.moveToTrash(ctx, d, src); err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		return nil
	case jobs.ActionCopy:
		return d.RunHook(func() error {
			return patchAction(ctx, "copy", src, slashClean(it.Dst), d, m.fileCache)
		}, "copy", src, slashClean(it.Dst), d.user)
	case jobs.ActionMove, jobs.ActionRename:
		dst := slashClean(it.Dst)
		return d.RunHook(func() error {
			return patchAction(ctx, "rename", src, dst, d, m.fileCache)
		}, "rename", src, dst, d.user)
	}
	return fmt.Errorf("unsupported action %s: %w", action, fberrors.ErrInvalidRequestParams)
}

// validateJobItem aplica exatamente as validações das rotas atuais
// (resourceDeleteHandler/resourcePatchHandler) antes de aceitar o job e,
// com forExecution, de novo na execução. Retorna o dst resolvido.
func validateJobItem(d *data, action string, it jobs.Item, forExecution bool) (string, int, error) {
	src := slashClean(it.Src)

	if action == jobs.ActionDelete {
		if src == "/" || !d.user.Perm.Delete {
			return "", http.StatusForbidden, fberrors.ErrPermissionDenied
		}
		if !d.Check(src) {
			return "", http.StatusForbidden, fberrors.ErrPermissionDenied
		}
		if _, err := d.user.Fs.Stat(src); err != nil {
			return "", errToStatus(err), err
		}
		if err := checkDescendants(d, src, ""); err != nil {
			return "", errToStatus(err), err
		}
		return "", 0, nil
	}

	dst := slashClean(it.Dst)
	if !d.Check(src) || !d.Check(dst) {
		return "", http.StatusForbidden, fberrors.ErrPermissionDenied
	}
	if dst == "/" || src == "/" {
		return "", http.StatusForbidden, fberrors.ErrPermissionDenied
	}
	switch action {
	case jobs.ActionCopy:
		if !d.user.Perm.Create {
			return "", http.StatusForbidden, fberrors.ErrPermissionDenied
		}
	case jobs.ActionMove, jobs.ActionRename:
		if !d.user.Perm.Rename {
			return "", http.StatusForbidden, fberrors.ErrPermissionDenied
		}
	default:
		return "", http.StatusBadRequest, fberrors.ErrInvalidRequestParams
	}
	if err := checkParent(src, dst); err != nil {
		return "", http.StatusBadRequest, err
	}
	if _, err := d.user.Fs.Stat(src); err != nil {
		return "", errToStatus(err), err
	}

	srcInfo, _ := d.user.Fs.Stat(src)
	dstInfo, _ := d.user.Fs.Stat(dst)
	same := os.SameFile(srcInfo, dstInfo)

	if action != jobs.ActionRename || !same {
		// Na execução de um copy já iniciado, dst existente é a cópia
		// parcial do próprio job: completar sobrescrevendo, sem 409.
		resumingCopy := forExecution && action == jobs.ActionCopy && it.Started
		if !it.Override && !it.Rename && !resumingCopy {
			if _, err := d.user.Fs.Stat(dst); err == nil {
				return "", http.StatusConflict, fberrors.ErrExist
			}
		}
		if it.Rename && !forExecution {
			dst = addVersionSuffix(dst, d.user.Fs)
		}
		if it.Override && !d.user.Perm.Modify {
			return "", http.StatusForbidden, fberrors.ErrPermissionDenied
		}
	}

	if err := checkDescendants(d, src, dst); err != nil {
		return "", errToStatus(err), err
	}
	return dst, 0, nil
}

type createJobRequest struct {
	Action string      `json:"action"`
	Items  []jobs.Item `json:"items"`
}

func (m *jobManager) createHandler() handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if m.store.Jobs == nil {
			return http.StatusInternalServerError, errors.New("jobs storage unavailable")
		}
		var req createJobRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
		if err := dec.Decode(&req); err != nil {
			return http.StatusBadRequest, err
		}
		switch req.Action {
		case jobs.ActionDelete, jobs.ActionCopy, jobs.ActionMove, jobs.ActionRename:
		default:
			return http.StatusBadRequest, fberrors.ErrInvalidRequestParams
		}
		if len(req.Items) == 0 || len(req.Items) > maxJobItems {
			return http.StatusBadRequest, fberrors.ErrInvalidRequestParams
		}

		items := make([]jobs.Item, 0, len(req.Items))
		seenDst := map[string]bool{}
		for _, it := range req.Items {
			it.Src = slashClean(it.Src)
			it.Status = jobs.StatusPending
			it.Started = false
			it.Error = ""
			it.Permanent = false // exclusão definitiva é só interna (lixeira)
			it.TrashID = ""
			if req.Action != jobs.ActionCopy && isProtectedMountPath(it.Src) {
				return http.StatusForbidden, errors.New("pasta de provedor conectado: desconecte em Configurações > Cofre e provedores")
			}
			dst, status, err := validateJobItem(d, req.Action, it, false)
			if err != nil {
				return status, err
			}
			if req.Action != jobs.ActionDelete {
				it.Dst = dst
				it.Rename = false // sufixo já resolvido e persistido em Dst
				if seenDst[dst] {
					return http.StatusConflict, fberrors.ErrExist
				}
				seenDst[dst] = true
			} else {
				it.Dst = ""
			}
			items = append(items, it)
		}

		idBytes := make([]byte, 8)
		if _, err := rand.Read(idBytes); err != nil {
			return http.StatusInternalServerError, err
		}
		now := time.Now().Unix()
		job := &jobs.Job{
			ID:        hex.EncodeToString(idBytes),
			UserID:    d.user.ID,
			Action:    req.Action,
			Status:    jobs.StatusPending,
			Items:     items,
			CreatedAt: now,
			UpdatedAt: now,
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

func (m *jobManager) listHandler() handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if m.store.Jobs == nil {
			return renderJSON(w, r, []*jobs.Job{})
		}
		all, err := m.store.Jobs.ListByUser(d.user.ID)
		if err != nil {
			return http.StatusInternalServerError, err
		}
		sort.Slice(all, func(i, k int) bool { return all[i].CreatedAt > all[k].CreatedAt })
		if len(all) > 50 {
			all = all[:50]
		}
		if all == nil {
			all = []*jobs.Job{}
		}
		return renderJSON(w, r, all)
	})
}

func (m *jobManager) getHandler() handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if m.store.Jobs == nil {
			return http.StatusNotFound, nil
		}
		job, err := m.store.Jobs.Get(mux.Vars(r)["id"])
		if err != nil || job.UserID != d.user.ID {
			return http.StatusNotFound, nil
		}
		return renderJSON(w, r, job)
	})
}
