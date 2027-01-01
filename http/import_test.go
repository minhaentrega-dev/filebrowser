package fbhttp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/mux"

	"github.com/filebrowser/filebrowser/v2/diskcache"
	"github.com/filebrowser/filebrowser/v2/jobs"
	"github.com/filebrowser/filebrowser/v2/settings"
	"github.com/filebrowser/filebrowser/v2/users"
	"github.com/filebrowser/filebrowser/v2/vault"
)

func TestImportRequiresAdmin(t *testing.T) {
	scope := t.TempDir()
	st := scopedUserStorage(t, scope, jobPerm, []byte("test-signing-key"))
	mgr := newJobManager(st, &settings.Server{}, diskcache.NewNoOp())
	vm, err := vault.New(vault.Config{
		Root: scope, StatePath: filepath.Join(scope, "state.json"),
		RunDir: filepath.Join(scope, "run"),
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr.vaultMgr = vm

	// Não-admin: 403 em browse e create.
	for _, handler := range []handleFunc{mgr.importBrowseHandler(), mgr.importCreateHandler()} {
		req, _ := http.NewRequest(http.MethodPost, "/api/import", strings.NewReader(`{"providerId":"x","paths":["a"],"dest":"/Importados"}`))
		req.Header.Set("X-Auth", signToken(t, jobPerm, []byte("test-signing-key")))
		rec := httptest.NewRecorder()
		handle(handler, "", st, &settings.Server{}).ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("não-admin devia dar 403, veio %d %s", rec.Code, rec.Body)
		}
	}
}

func TestJobCancelAndRetry(t *testing.T) {
	scope := t.TempDir()
	adminPerm := users.Permissions{Admin: true, Create: true, Modify: true, Rename: true, Delete: true, Download: true}
	st := scopedUserStorage(t, scope, adminPerm, []byte("test-signing-key"))
	mgr := newJobManager(st, &settings.Server{}, diskcache.NewNoOp())

	job := &jobs.Job{
		ID: "importcancel1", UserID: 1, Action: jobs.ActionImport,
		Status: jobs.StatusPending, CreatedAt: time.Now().Unix(),
		Items: []jobs.Item{{Src: "fotos", Status: jobs.StatusPending}},
	}
	job.Recount()
	if err := st.Jobs.Save(job); err != nil {
		t.Fatal(err)
	}

	call := func(handler handleFunc, path string) *httptest.ResponseRecorder {
		req, _ := http.NewRequest(http.MethodPost, path, http.NoBody)
		req.Header.Set("X-Auth", signToken(t, adminPerm, []byte("test-signing-key")))
		rec := httptest.NewRecorder()
		// mux vars: usa o roteador real pra preencher {id}
		muxHandler := handle(handler, "", st, &settings.Server{})
		muxHandler.ServeHTTP(rec, mux.SetURLVars(req, map[string]string{"id": job.ID}))
		return rec
	}

	rec := call(mgr.cancelHandler(), "/api/jobs/importcancel1/cancel")
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel: %d %s", rec.Code, rec.Body)
	}
	got, _ := st.Jobs.Get(job.ID)
	if got.Status != jobs.StatusCancelled {
		t.Fatalf("job devia estar cancelled: %+v", got)
	}

	rec = call(mgr.retryHandler(), "/api/jobs/importcancel1/retry")
	if rec.Code != http.StatusOK {
		t.Fatalf("retry: %d %s", rec.Code, rec.Body)
	}
	var retried jobs.Job
	_ = json.Unmarshal(rec.Body.Bytes(), &retried)
	if retried.Status == jobs.StatusCancelled {
		t.Fatalf("retry não relançou: %+v", retried)
	}
}
