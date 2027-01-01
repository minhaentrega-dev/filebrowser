package fbhttp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/filebrowser/filebrowser/v2/diskcache"
	"github.com/filebrowser/filebrowser/v2/jobs"
	"github.com/filebrowser/filebrowser/v2/settings"
	"github.com/filebrowser/filebrowser/v2/storage"
	"github.com/filebrowser/filebrowser/v2/users"
)

var jobPerm = users.Permissions{Create: true, Modify: true, Rename: true, Delete: true, Download: true}

func postJob(t *testing.T, st *storage.Storage, mgr *jobManager, perm users.Permissions, body string) *httptest.ResponseRecorder {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, "/api/jobs", strings.NewReader(body))
	req.Header.Set("X-Auth", signToken(t, perm, []byte("test-signing-key")))
	rec := httptest.NewRecorder()
	handle(mgr.createHandler(), "", st, &settings.Server{}).ServeHTTP(rec, req)
	return rec
}

func waitJob(t *testing.T, st *storage.Storage, id string) *jobs.Job {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		j, err := st.Jobs.Get(id)
		if err == nil && (j.Status == jobs.StatusDone || j.Status == jobs.StatusError) {
			return j
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("job %s não concluiu", id)
	return nil
}

func writeScope(t *testing.T, scope, name, content string) {
	t.Helper()
	p := filepath.Join(scope, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestJobsBatchDeleteCopyMove(t *testing.T) {
	scope := t.TempDir()
	writeScope(t, scope, "a.txt", "a")
	writeScope(t, scope, "b.txt", "b")
	writeScope(t, scope, "dir/c.txt", "c")
	writeScope(t, scope, "move-me.txt", "m")
	st := scopedUserStorage(t, scope, jobPerm, []byte("test-signing-key"))
	mgr := newJobManager(st, &settings.Server{}, diskcache.NewNoOp())

	// copy em lote
	rec := postJob(t, st, mgr, jobPerm, `{"action":"copy","items":[{"src":"/a.txt","dst":"/copia/a.txt"},{"src":"/dir","dst":"/copia/dir"}]}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("copy: %d %s", rec.Code, rec.Body)
	}
	var job jobs.Job
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	if done := waitJob(t, st, job.ID); done.Status != jobs.StatusDone || done.Done != 2 {
		t.Fatalf("copy job: %+v", done)
	}
	if b, _ := os.ReadFile(filepath.Join(scope, "copia/dir/c.txt")); string(b) != "c" {
		t.Fatalf("cópia errada: %q", b)
	}

	// move em lote
	rec = postJob(t, st, mgr, jobPerm, `{"action":"move","items":[{"src":"/move-me.txt","dst":"/movido.txt"}]}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("move: %d %s", rec.Code, rec.Body)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &job)
	if done := waitJob(t, st, job.ID); done.Status != jobs.StatusDone {
		t.Fatalf("move job: %+v", done)
	}
	if _, err := os.Stat(filepath.Join(scope, "movido.txt")); err != nil {
		t.Fatal("movido.txt não existe")
	}

	// delete em lote
	rec = postJob(t, st, mgr, jobPerm, `{"action":"delete","items":[{"src":"/a.txt"},{"src":"/b.txt"},{"src":"/copia"}]}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &job)
	if done := waitJob(t, st, job.ID); done.Status != jobs.StatusDone || done.Done != 3 {
		t.Fatalf("delete job: %+v", done)
	}
	for _, p := range []string{"a.txt", "b.txt", "copia"} {
		if _, err := os.Stat(filepath.Join(scope, p)); !os.IsNotExist(err) {
			t.Fatalf("%s deveria ter sido apagado", p)
		}
	}

	// GET lista os jobs do usuário
	req, _ := http.NewRequest(http.MethodGet, "/api/jobs", http.NoBody)
	req.Header.Set("X-Auth", signToken(t, jobPerm, []byte("test-signing-key")))
	rec = httptest.NewRecorder()
	handle(mgr.listHandler(), "", st, &settings.Server{}).ServeHTTP(rec, req)
	var list []jobs.Job
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list) != 3 {
		t.Fatalf("lista: %v len=%d body=%s", err, len(list), rec.Body)
	}
}

func TestJobsResumeAfterRestartAndIdempotency(t *testing.T) {
	scope := t.TempDir()
	writeScope(t, scope, "keep.txt", "keep")
	writeScope(t, scope, "partial.txt", "par") // cópia parcial de copy interrompido
	writeScope(t, scope, "src.txt", "conteudo-inteiro")
	writeScope(t, scope, "already-moved.txt", "m")
	st := scopedUserStorage(t, scope, jobPerm, []byte("test-signing-key"))

	// Job "em execução" quando o serviço caiu: 1 item feito, resto pendente,
	// incluindo delete já efetivado, move já efetivado e copy parcial.
	job := &jobs.Job{
		ID: "resume1", UserID: 1, Action: jobs.ActionDelete, Status: jobs.StatusRunning,
		CreatedAt: time.Now().Unix(),
		Items: []jobs.Item{
			{Src: "/keep.txt", Status: jobs.StatusDone, Started: true},
			{Src: "/sumiu.txt", Status: jobs.StatusPending},
		},
	}
	job.Recount()
	if err := st.Jobs.Save(job); err != nil {
		t.Fatal(err)
	}
	moveJob := &jobs.Job{
		ID: "resume2", UserID: 1, Action: jobs.ActionMove, Status: jobs.StatusPending,
		CreatedAt: time.Now().Unix(),
		Items:     []jobs.Item{{Src: "/origem.txt", Dst: "/already-moved.txt", Status: jobs.StatusPending, Started: true}},
	}
	moveJob.Recount()
	if err := st.Jobs.Save(moveJob); err != nil {
		t.Fatal(err)
	}
	copyJob := &jobs.Job{
		ID: "resume3", UserID: 1, Action: jobs.ActionCopy, Status: jobs.StatusRunning,
		CreatedAt: time.Now().Unix(),
		Items:     []jobs.Item{{Src: "/src.txt", Dst: "/partial.txt", Status: jobs.StatusPending, Started: true}},
	}
	copyJob.Recount()
	if err := st.Jobs.Save(copyJob); err != nil {
		t.Fatal(err)
	}

	// "Restart": manager novo sobre o mesmo DB retoma tudo.
	mgr := newJobManager(st, &settings.Server{}, diskcache.NewNoOp())
	mgr.resume()

	if done := waitJob(t, st, "resume1"); done.Status != jobs.StatusDone || done.Done != 2 {
		t.Fatalf("resume delete: %+v", done)
	}
	if _, err := os.Stat(filepath.Join(scope, "keep.txt")); err != nil {
		t.Fatal("item já feito não deveria rodar de novo")
	}
	if done := waitJob(t, st, "resume2"); done.Status != jobs.StatusDone {
		t.Fatalf("resume move idempotente: %+v", done)
	}
	if done := waitJob(t, st, "resume3"); done.Status != jobs.StatusDone {
		t.Fatalf("resume copy: %+v", done)
	}
	if b, _ := os.ReadFile(filepath.Join(scope, "partial.txt")); string(b) != "conteudo-inteiro" {
		t.Fatalf("copy retomado incompleto: %q", b)
	}
	if _, err := os.Stat(filepath.Join(scope, "partial(1).txt")); !os.IsNotExist(err) {
		t.Fatal("copy retomado duplicou lixo versionado")
	}
}

func TestJobsValidationPermissionConflictAndRules(t *testing.T) {
	scope := t.TempDir()
	writeScope(t, scope, "a.txt", "a")
	writeScope(t, scope, "exists.txt", "e")
	writeScope(t, scope, "src/secret/marker.txt", "SECRET")
	writeScope(t, scope, "src/public.txt", "public")

	// Sem permissão de apagar/criar: 403 antes de aceitar.
	noPerm := users.Permissions{Download: true}
	st := scopedUserStorage(t, scope, noPerm, []byte("test-signing-key"))
	mgr := newJobManager(st, &settings.Server{}, diskcache.NewNoOp())
	if rec := postJob(t, st, mgr, noPerm, `{"action":"delete","items":[{"src":"/a.txt"}]}`); rec.Code != http.StatusForbidden {
		t.Fatalf("delete sem perm: %d", rec.Code)
	}
	if rec := postJob(t, st, mgr, noPerm, `{"action":"copy","items":[{"src":"/a.txt","dst":"/b.txt"}]}`); rec.Code != http.StatusForbidden {
		t.Fatalf("copy sem perm: %d", rec.Code)
	}
	if _, err := os.Stat(filepath.Join(scope, "a.txt")); err != nil {
		t.Fatal("nada deveria ter sido apagado")
	}

	// Conflito sem override/rename: 409. Raiz: 403. Pai dentro do filho: 400.
	st2 := scopedUserStorage(t, scope, jobPerm, []byte("test-signing-key"))
	mgr2 := newJobManager(st2, &settings.Server{}, diskcache.NewNoOp())
	if rec := postJob(t, st2, mgr2, jobPerm, `{"action":"copy","items":[{"src":"/a.txt","dst":"/exists.txt"}]}`); rec.Code != http.StatusConflict {
		t.Fatalf("conflito: %d %s", rec.Code, rec.Body)
	}
	if rec := postJob(t, st2, mgr2, jobPerm, `{"action":"delete","items":[{"src":"/"}]}`); rec.Code != http.StatusForbidden {
		t.Fatalf("raiz: %d", rec.Code)
	}
	if rec := postJob(t, st2, mgr2, jobPerm, `{"action":"move","items":[{"src":"/src","dst":"/src/dentro"}]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("checkParent: %d", rec.Code)
	}

	// Regra negando descendente bloqueia apagar/copiar o pai.
	st3 := denyRuleStorage(t, scope, "/src/secret", jobPerm, []byte("test-signing-key"))
	mgr3 := newJobManager(st3, &settings.Server{}, diskcache.NewNoOp())
	if rec := postJob(t, st3, mgr3, jobPerm, `{"action":"delete","items":[{"src":"/src"}]}`); rec.Code != http.StatusForbidden {
		t.Fatalf("descendente negado (delete): %d %s", rec.Code, rec.Body)
	}
	if rec := postJob(t, st3, mgr3, jobPerm, `{"action":"copy","items":[{"src":"/src","dst":"/copia-src"}]}`); rec.Code != http.StatusForbidden {
		t.Fatalf("descendente negado (copy): %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(scope, "src/secret/marker.txt")); err != nil {
		t.Fatal("arquivo negado não deveria ter sido tocado")
	}
}

func TestJobsSymlinkEscapeNotCopied(t *testing.T) {
	root := t.TempDir()
	scope := filepath.Join(root, "user")
	if err := os.MkdirAll(filepath.Join(scope, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeScope(t, scope, "dir/normal.txt", "in-scope")
	secret := filepath.Join(root, "secret.txt")
	if err := os.WriteFile(secret, []byte("OUT-OF-SCOPE"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(scope, "dir/link.txt")); err != nil {
		t.Skipf("sem symlink: %v", err)
	}
	st := scopedUserStorage(t, scope, jobPerm, []byte("test-signing-key"))
	mgr := newJobManager(st, &settings.Server{}, diskcache.NewNoOp())
	rec := postJob(t, st, mgr, jobPerm, `{"action":"copy","items":[{"src":"/dir","dst":"/copia"}]}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("copy: %d %s", rec.Code, rec.Body)
	}
	var job jobs.Job
	_ = json.Unmarshal(rec.Body.Bytes(), &job)
	done := waitJob(t, st, job.ID)
	// O link que escapa não pode virar cópia do segredo (erro no item é ok).
	if b, err := os.ReadFile(filepath.Join(scope, "copia/link.txt")); err == nil && strings.Contains(string(b), "OUT-OF-SCOPE") {
		t.Fatalf("job vazou symlink: status=%s", done.Status)
	}
	if b, _ := os.ReadFile(secret); string(b) != "OUT-OF-SCOPE" {
		t.Fatal("segredo alterado")
	}
}
