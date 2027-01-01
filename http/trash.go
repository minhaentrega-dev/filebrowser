package fbhttp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/gorilla/mux"
	"github.com/spf13/afero"

	fberrors "github.com/filebrowser/filebrowser/v2/errors"
	"github.com/filebrowser/filebrowser/v2/files"
	"github.com/filebrowser/filebrowser/v2/fileutils"
	"github.com/filebrowser/filebrowser/v2/jobs"
	"github.com/filebrowser/filebrowser/v2/trash"
)

// Lixeira estilo Google Drive: apagar move o item para a pasta oculta
// /.minhanuvem-lixeira/<id> dentro do escopo do usuário (rename no mesmo
// filesystem, instantâneo mesmo para pastas gigantes) e guarda metadados
// no BoltDB. A pasta é bloqueada em data.Check, então não aparece na
// listagem/busca nem é acessível por share/link antigo. Restaurar move de
// volta; excluir permanentemente/esvaziar roda como job em segundo plano;
// o expurgo automático apaga o que passou do prazo de retenção
// (configurável 7–90 dias, padrão 30), no boot e de hora em hora.

const trashDir = "/.minhanuvem-lixeira"

func isTrashPath(p string) bool {
	p = slashClean(p)
	return p == trashDir || strings.HasPrefix(p, trashDir+"/")
}

func trashItemPath(id string) string { return trashDir + "/" + id }

func newTrashID() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// trashSize soma o tamanho do item (arquivo ou árvore). Erros de leitura
// são ignorados: tamanho é informativo, não pode travar o apagar.
func trashSize(afs afero.Fs, p string, isDir bool) int64 {
	if !isDir {
		if info, err := afs.Stat(p); err == nil {
			return info.Size()
		}
		return 0
	}
	var total int64
	_ = afero.Walk(afs, p, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}

// moveToTrash é o novo "apagar": shares e miniaturas são limpos como antes
// (link antigo morre na hora), o conteúdo vai para a lixeira e os
// metadados são persistidos. Se persistir falhar, tenta mover de volta.
func (m *jobManager) moveToTrash(ctx context.Context, d *data, src string) error {
	src = slashClean(src)
	if src == "/" || isTrashPath(src) || !d.user.Perm.Delete || !d.Check(src) {
		return fberrors.ErrPermissionDenied
	}
	if m.store.Trash == nil {
		return errors.New("trash storage unavailable")
	}
	file, err := files.NewFileInfo(&files.FileOptions{
		Fs: d.user.Fs, Path: src, Modify: d.user.Perm.Modify,
		Expand: false, ReadHeader: d.server.TypeDetectionByHeader, Checker: d,
	})
	if err != nil {
		return err
	}
	if err := checkDescendants(d, src, ""); err != nil {
		return err
	}
	if err := d.store.Share.DeleteWithPathPrefix(file.Path, d.user.ID); err != nil {
		log.Printf("WARNING: trash: deleting shares of %s: %s", src, err)
	}
	if err := delThumbs(ctx, m.fileCache, file); err != nil {
		return err
	}

	id, err := newTrashID()
	if err != nil {
		return err
	}
	item := &trash.Item{
		ID:           id,
		UserID:       d.user.ID,
		Name:         path.Base(src),
		OriginalPath: src,
		IsDir:        file.IsDir,
		Size:         trashSize(d.user.Fs, src, file.IsDir),
		DeletedAt:    m.now().Unix(),
	}
	dst := trashItemPath(id)
	err = d.RunHook(func() error {
		if err := d.user.Fs.MkdirAll(trashDir, d.settings.DirMode); err != nil {
			return err
		}
		return fileutils.MoveFile(d.user.Fs, src, dst, d.settings.FileMode, d.settings.DirMode)
	}, "delete", src, "", d.user)
	if err != nil {
		return err
	}
	if err := m.store.Trash.Save(item); err != nil {
		// Sem metadados o item ficaria órfão/invisível: tenta desfazer.
		if rbErr := fileutils.MoveFile(d.user.Fs, dst, src, d.settings.FileMode, d.settings.DirMode); rbErr != nil {
			log.Printf("ERROR: trash: metadata save failed and rollback failed for %s -> %s: %v / %v", src, dst, err, rbErr)
		}
		return err
	}
	return nil
}

// permanentDelete apaga de vez um item da lixeira (conteúdo + metadados).
// Idempotente: conteúdo ou metadado já ausente = ok.
func (m *jobManager) permanentDelete(d *data, trashID string) error {
	if !d.user.Perm.Delete {
		return fberrors.ErrPermissionDenied
	}
	if err := d.user.Fs.RemoveAll(trashItemPath(trashID)); err != nil && !os.IsNotExist(err) {
		return err
	}
	if m.store.Trash != nil {
		return m.store.Trash.Delete(trashID)
	}
	return nil
}

type trashItemResponse struct {
	*trash.Item
	ExpiresAt     int64 `json:"expiresAt"`
	DaysRemaining int   `json:"daysRemaining"`
}

type trashListResponse struct {
	Items         []trashItemResponse `json:"items"`
	RetentionDays int                 `json:"retentionDays"`
	TotalSize     int64               `json:"totalSize"`
}

func (m *jobManager) trashListHandler() handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		retention := d.settings.GetTrashRetentionDays()
		resp := trashListResponse{Items: []trashItemResponse{}, RetentionDays: retention}
		if m.store.Trash == nil {
			return renderJSON(w, r, resp)
		}
		items, err := m.store.Trash.ListByUser(d.user.ID)
		if err != nil {
			return http.StatusInternalServerError, err
		}
		sort.Slice(items, func(i, k int) bool { return items[i].DeletedAt > items[k].DeletedAt })
		now := m.now()
		for _, it := range items {
			expires := time.Unix(it.DeletedAt, 0).Add(time.Duration(retention) * 24 * time.Hour)
			days := int(time.Until(expires).Hours() / 24)
			if expires.After(now) && days < 1 {
				days = 1 // ainda resta parte do último dia
			}
			if days < 0 {
				days = 0
			}
			resp.Items = append(resp.Items, trashItemResponse{
				Item: it, ExpiresAt: expires.Unix(), DaysRemaining: days,
			})
			resp.TotalSize += it.Size
		}
		return renderJSON(w, r, resp)
	})
}

// trashRestoreHandler move o item de volta ao caminho original. Conflito de
// nome: 409, ou ?onConflict=rename para restaurar com sufixo de versão.
func (m *jobManager) trashRestoreHandler() handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if m.store.Trash == nil {
			return http.StatusInternalServerError, errors.New("trash storage unavailable")
		}
		if !d.user.Perm.Create {
			return http.StatusForbidden, fberrors.ErrPermissionDenied
		}
		item, err := m.store.Trash.Get(mux.Vars(r)["id"])
		if err != nil || item.UserID != d.user.ID {
			return http.StatusNotFound, nil
		}
		dst := slashClean(item.OriginalPath)
		if dst == "/" || isTrashPath(dst) || !d.Check(dst) {
			return http.StatusForbidden, fberrors.ErrPermissionDenied
		}
		if _, err := d.user.Fs.Stat(dst); err == nil {
			if r.URL.Query().Get("onConflict") != "rename" {
				return http.StatusConflict, fberrors.ErrExist
			}
			dst = addVersionSuffix(dst, d.user.Fs)
		}
		src := trashItemPath(item.ID)
		if _, err := d.user.Fs.Stat(src); err != nil {
			return errToStatus(err), err
		}
		err = d.RunHook(func() error {
			if dir := path.Dir(dst); dir != "/" {
				if err := d.user.Fs.MkdirAll(dir, d.settings.DirMode); err != nil {
					return err
				}
			}
			return fileutils.MoveFile(d.user.Fs, src, dst, d.settings.FileMode, d.settings.DirMode)
		}, "rename", src, dst, d.user)
		if err != nil {
			return errToStatus(err), err
		}
		if err := m.store.Trash.Delete(item.ID); err != nil {
			log.Printf("WARNING: trash: restored %s but metadata delete failed: %v", dst, err)
		}
		return renderJSON(w, r, map[string]string{"path": dst})
	})
}

type trashDeleteRequest struct {
	IDs []string `json:"ids"`
}

// enqueuePermanentDelete cria um job de exclusão definitiva (segundo plano,
// sobrevive a fechar a aba/restart) para os itens dados.
func (m *jobManager) enqueuePermanentDelete(d *data, items []*trash.Item) (*jobs.Job, error) {
	jobItems := make([]jobs.Item, 0, len(items))
	for _, it := range items {
		jobItems = append(jobItems, jobs.Item{
			Src: trashItemPath(it.ID), Status: jobs.StatusPending,
			Permanent: true, TrashID: it.ID,
		})
	}
	idBytes := make([]byte, 8)
	if _, err := rand.Read(idBytes); err != nil {
		return nil, err
	}
	now := m.now().Unix()
	job := &jobs.Job{
		ID: hex.EncodeToString(idBytes), UserID: d.user.ID,
		Action: jobs.ActionDelete, Status: jobs.StatusPending,
		Items: jobItems, CreatedAt: now, UpdatedAt: now,
	}
	job.Recount()
	if err := m.store.Jobs.Save(job); err != nil {
		return nil, err
	}
	m.launch(job.ID)
	return job, nil
}

func (m *jobManager) trashDeleteHandler() handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if m.store.Trash == nil || m.store.Jobs == nil {
			return http.StatusInternalServerError, errors.New("trash storage unavailable")
		}
		if !d.user.Perm.Delete {
			return http.StatusForbidden, fberrors.ErrPermissionDenied
		}
		var req trashDeleteRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		if err := dec.Decode(&req); err != nil {
			return http.StatusBadRequest, err
		}
		if len(req.IDs) == 0 || len(req.IDs) > maxJobItems {
			return http.StatusBadRequest, fberrors.ErrInvalidRequestParams
		}
		var items []*trash.Item
		for _, id := range req.IDs {
			it, err := m.store.Trash.Get(id)
			if err != nil || it.UserID != d.user.ID {
				return http.StatusNotFound, nil
			}
			items = append(items, it)
		}
		job, err := m.enqueuePermanentDelete(d, items)
		if err != nil {
			return http.StatusInternalServerError, err
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusAccepted)
		return 0, json.NewEncoder(w).Encode(job)
	})
}

func (m *jobManager) trashEmptyHandler() handleFunc {
	return withUser(func(w http.ResponseWriter, r *http.Request, d *data) (int, error) {
		if m.store.Trash == nil || m.store.Jobs == nil {
			return http.StatusInternalServerError, errors.New("trash storage unavailable")
		}
		if !d.user.Perm.Delete {
			return http.StatusForbidden, fberrors.ErrPermissionDenied
		}
		items, err := m.store.Trash.ListByUser(d.user.ID)
		if err != nil {
			return http.StatusInternalServerError, err
		}
		if len(items) == 0 {
			return renderJSON(w, r, map[string]int{"emptied": 0})
		}
		job, err := m.enqueuePermanentDelete(d, items)
		if err != nil {
			return http.StatusInternalServerError, err
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusAccepted)
		return 0, json.NewEncoder(w).Encode(job)
	})
}

// purgeExpired apaga permanentemente os itens além do prazo de retenção
// vigente (recalculado pela data de exclusão: mudar o prazo vale para os
// itens já na lixeira). Idempotente e independente de navegador.
func (m *jobManager) purgeExpired(now time.Time) (int, error) {
	if m.store.Trash == nil {
		return 0, nil
	}
	set, err := m.store.Settings.Get()
	if err != nil {
		return 0, err
	}
	retention := time.Duration(set.GetTrashRetentionDays()) * 24 * time.Hour
	items, err := m.store.Trash.ListAll()
	if err != nil {
		return 0, err
	}
	purged := 0
	for _, it := range items {
		if !time.Unix(it.DeletedAt, 0).Add(retention).Before(now) {
			continue
		}
		d, err := m.buildData(it.UserID)
		if err != nil {
			log.Printf("trash: purge %s: user %d: %v", it.ID, it.UserID, err)
			continue
		}
		// Expurgo é do sistema: não exige Perm.Delete atual do usuário.
		if err := d.user.Fs.RemoveAll(trashItemPath(it.ID)); err != nil && !os.IsNotExist(err) {
			log.Printf("trash: purge %s: %v", it.ID, err)
			continue
		}
		if err := m.store.Trash.Delete(it.ID); err != nil {
			log.Printf("trash: purge %s metadata: %v", it.ID, err)
			continue
		}
		purged++
	}
	if purged > 0 {
		log.Printf("trash: expurgados %d item(ns) além do prazo de retenção", purged)
	}
	return purged, nil
}

// startTrashPurge roda o expurgo no boot e de hora em hora.
func (m *jobManager) startTrashPurge() {
	if m.store.Trash == nil {
		return
	}
	go func() {
		for {
			if _, err := m.purgeExpired(m.now()); err != nil {
				log.Printf("trash: purge: %v", err)
			}
			time.Sleep(time.Hour)
		}
	}()
}
