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

	"github.com/gorilla/mux"

	"github.com/filebrowser/filebrowser/v2/diskcache"
	"github.com/filebrowser/filebrowser/v2/jobs"
	"github.com/filebrowser/filebrowser/v2/settings"
	"github.com/filebrowser/filebrowser/v2/storage"
	"github.com/filebrowser/filebrowser/v2/users"
)

func trashReq(t *testing.T, st *storage.Storage, h handleFunc, perm users.Permissions, method, url, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *strings.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	} else {
		rdr = strings.NewReader("")
	}
	req, _ := http.NewRequest(method, url, rdr)
	req.Header.Set("X-Auth", signToken(t, perm, []byte("test-signing-key")))
	rec := httptest.NewRecorder()
	handle(h, "", st, &settings.Server{}).ServeHTTP(rec, req)
	return rec
}

func listTrash(t *testing.T, st *storage.Storage, mgr *jobManager, perm users.Permissions) trashListResponse {
	t.Helper()
	rec := trashReq(t, st, mgr.trashListHandler(), perm, http.MethodGet, "/api/trash", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list trash: %d %s", rec.Code, rec.Body)
	}
	var resp trashListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestTrashDeleteRestoreAndConflict(t *testing.T) {
	scope := t.TempDir()
	writeScope(t, scope, "doc.txt", "conteudo")
	writeScope(t, scope, "pasta/foto.jpg", "jpeg")
	st := scopedUserStorage(t, scope, jobPerm, []byte("test-signing-key"))
	mgr := newJobManager(st, &settings.Server{}, diskcache.NewNoOp())

	// Apagar via job vai para a lixeira, não some de vez.
	rec := postJob(t, st, mgr, jobPerm, `{"action":"delete","items":[{"src":"/doc.txt"},{"src":"/pasta"}]}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("delete job: %d %s", rec.Code, rec.Body)
	}
	var job jobs.Job
	_ = json.Unmarshal(rec.Body.Bytes(), &job)
	if done := waitJob(t, st, job.ID); done.Status != jobs.StatusDone {
		t.Fatalf("delete job: %+v", done)
	}
	for _, p := range []string{"doc.txt", "pasta"} {
		if _, err := os.Stat(filepath.Join(scope, p)); !os.IsNotExist(err) {
			t.Fatalf("%s deveria ter saído da listagem", p)
		}
	}
	resp := listTrash(t, st, mgr, jobPerm)
	if len(resp.Items) != 2 || resp.RetentionDays != 30 {
		t.Fatalf("lixeira: %+v", resp)
	}
	if resp.TotalSize != int64(len("conteudo")+len("jpeg")) {
		t.Fatalf("tamanho total: %d", resp.TotalSize)
	}
	var docID string
	for _, it := range resp.Items {
		if it.OriginalPath == "/doc.txt" {
			docID = it.ID
			if it.DaysRemaining < 29 || it.DaysRemaining > 30 {
				t.Fatalf("dias restantes: %d", it.DaysRemaining)
			}
		}
		// Conteúdo preservado na pasta oculta.
		if _, err := os.Stat(filepath.Join(scope, ".minhanuvem-lixeira", it.ID)); err != nil {
			t.Fatalf("conteúdo da lixeira ausente: %v", err)
		}
	}

	// Pasta da lixeira não é acessível pela rota normal.
	rec = trashReq(t, st, resourceGetHandler, jobPerm, http.MethodGet, "/.minhanuvem-lixeira", "")
	if rec.Code == http.StatusOK {
		t.Fatal("lixeira acessível via /api/resources")
	}

	// Restaurar volta ao caminho original com conteúdo intacto.
	rec = restoreViaMux(t, st, mgr, jobPerm, docID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", rec.Code, rec.Body)
	}
	if b, _ := os.ReadFile(filepath.Join(scope, "doc.txt")); string(b) != "conteudo" {
		t.Fatalf("restaurado errado: %q", b)
	}
}

func TestTrashRestoreConflictDirect(t *testing.T) {
	scope := t.TempDir()
	writeScope(t, scope, "a.txt", "original")
	st := scopedUserStorage(t, scope, jobPerm, []byte("test-signing-key"))
	mgr := newJobManager(st, &settings.Server{}, diskcache.NewNoOp())

	d, err := mgr.buildData(1)
	if err != nil {
		t.Fatal(err)
	}
	// buildData usa scope do servidor; nos testes o Fs vem do customFSUser.
	if err := mgr.moveToTrash(t.Context(), d, "/a.txt"); err != nil {
		t.Fatal(err)
	}
	resp := listTrash(t, st, mgr, jobPerm)
	if len(resp.Items) != 1 {
		t.Fatalf("lixeira: %+v", resp)
	}
	id := resp.Items[0].ID

	// Novo arquivo no caminho original: restaurar sem onConflict = 409.
	writeScope(t, scope, "a.txt", "novo")
	rec := restoreViaMux(t, st, mgr, jobPerm, id, "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("conflito: %d %s", rec.Code, rec.Body)
	}
	// Com onConflict=rename restaura com sufixo, sem sobrescrever o novo.
	rec = restoreViaMux(t, st, mgr, jobPerm, id, "?onConflict=rename")
	if rec.Code != http.StatusOK {
		t.Fatalf("restore rename: %d %s", rec.Code, rec.Body)
	}
	if b, _ := os.ReadFile(filepath.Join(scope, "a.txt")); string(b) != "novo" {
		t.Fatalf("arquivo novo sobrescrito: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(scope, "a(1).txt")); string(b) != "original" {
		t.Fatalf("restaurado com sufixo errado: %q", b)
	}
	if resp := listTrash(t, st, mgr, jobPerm); len(resp.Items) != 0 {
		t.Fatalf("lixeira deveria estar vazia: %+v", resp)
	}
}

func restoreViaMux(t *testing.T, st *storage.Storage, mgr *jobManager, perm users.Permissions, id, query string) *httptest.ResponseRecorder {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, "/api/trash/"+id+"/restore"+query, strings.NewReader(""))
	req.Header.Set("X-Auth", signToken(t, perm, []byte("test-signing-key")))
	rec := httptest.NewRecorder()
	// Replica o roteamento real para o mux.Vars funcionar.
	handler := handle(mgr.trashRestoreHandler(), "", st, &settings.Server{})
	req = mux.SetURLVars(req, map[string]string{"id": id})
	handler.ServeHTTP(rec, req)
	return rec
}

func TestTrashPurgeRetentionAndLimits(t *testing.T) {
	scope := t.TempDir()
	writeScope(t, scope, "velho.txt", "v")
	writeScope(t, scope, "novo.txt", "n")
	st := scopedUserStorage(t, scope, jobPerm, []byte("test-signing-key"))
	mgr := newJobManager(st, &settings.Server{}, diskcache.NewNoOp())

	base := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	mgr.now = func() time.Time { return base.Add(-40 * 24 * time.Hour) }
	d, err := mgr.buildData(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.moveToTrash(t.Context(), d, "/velho.txt"); err != nil {
		t.Fatal(err)
	}
	mgr.now = func() time.Time { return base.Add(-10 * 24 * time.Hour) }
	if err := mgr.moveToTrash(t.Context(), d, "/novo.txt"); err != nil {
		t.Fatal(err)
	}

	// Padrão 30d: só o de 40 dias expurga.
	purged, err := mgr.purgeExpired(base)
	if err != nil || purged != 1 {
		t.Fatalf("purge 30d: purged=%d err=%v", purged, err)
	}
	resp := listTrash(t, st, mgr, jobPerm)
	if len(resp.Items) != 1 || resp.Items[0].Name != "novo.txt" {
		t.Fatalf("restou: %+v", resp.Items)
	}
	// Idempotente.
	if purged, _ := mgr.purgeExpired(base); purged != 0 {
		t.Fatalf("purge de novo: %d", purged)
	}

	// Encurtar o prazo para 7d vale para quem já está na lixeira (10d > 7d).
	set, _ := st.Settings.Get()
	set.TrashRetentionDays = 7
	if err := st.Settings.Save(set); err != nil {
		t.Fatal(err)
	}
	if purged, _ := mgr.purgeExpired(base); purged != 1 {
		t.Fatalf("purge 7d: %d", purged)
	}
	if resp := listTrash(t, st, mgr, jobPerm); len(resp.Items) != 0 || resp.RetentionDays != 7 {
		t.Fatalf("lixeira final: %+v", resp)
	}

	// Limites da configuração.
	for _, tc := range []struct{ in, want int }{{0, 30}, {1, 7}, {7, 7}, {30, 30}, {90, 90}, {365, 90}} {
		s := &settings.Settings{TrashRetentionDays: tc.in}
		if got := s.GetTrashRetentionDays(); got != tc.want {
			t.Fatalf("retenção %d: got %d want %d", tc.in, got, tc.want)
		}
	}
}

func TestTrashPermanentDeleteEmptyAndPermissions(t *testing.T) {
	scope := t.TempDir()
	writeScope(t, scope, "x.txt", "x")
	writeScope(t, scope, "y.txt", "y")
	st := scopedUserStorage(t, scope, jobPerm, []byte("test-signing-key"))
	mgr := newJobManager(st, &settings.Server{}, diskcache.NewNoOp())
	d, err := mgr.buildData(1)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/x.txt", "/y.txt"} {
		if err := mgr.moveToTrash(t.Context(), d, p); err != nil {
			t.Fatal(err)
		}
	}
	resp := listTrash(t, st, mgr, jobPerm)
	if len(resp.Items) != 2 {
		t.Fatalf("lixeira: %+v", resp)
	}

	// Sem permissão de apagar: 403 no delete permanente e no esvaziar.
	noPerm := users.Permissions{Download: true}
	body := `{"ids":["` + resp.Items[0].ID + `"]}`
	if err := st.Users.Save(&users.User{ID: 1, Username: "u", Password: "pw", Perm: noPerm}); err != nil {
		t.Fatal(err)
	}
	if rec := trashReq(t, st, mgr.trashDeleteHandler(), noPerm, http.MethodPost, "/api/trash/delete", body); rec.Code != http.StatusForbidden {
		t.Fatalf("delete permanente sem perm: %d", rec.Code)
	}
	if rec := trashReq(t, st, mgr.trashEmptyHandler(), noPerm, http.MethodPost, "/api/trash/empty", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("esvaziar sem perm: %d", rec.Code)
	}
	if err := st.Users.Save(&users.User{ID: 1, Username: "u", Password: "pw", Perm: jobPerm}); err != nil {
		t.Fatal(err)
	}

	// Excluir permanentemente um item (job em segundo plano).
	rec := trashReq(t, st, mgr.trashDeleteHandler(), jobPerm, http.MethodPost, "/api/trash/delete", body)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("delete permanente: %d %s", rec.Code, rec.Body)
	}
	var job jobs.Job
	_ = json.Unmarshal(rec.Body.Bytes(), &job)
	if done := waitJob(t, st, job.ID); done.Status != jobs.StatusDone {
		t.Fatalf("job delete permanente: %+v", done)
	}
	if resp := listTrash(t, st, mgr, jobPerm); len(resp.Items) != 1 {
		t.Fatalf("restou 1 esperado: %+v", resp.Items)
	}

	// Esvaziar apaga o resto de vez (conteúdo + metadados).
	rec = trashReq(t, st, mgr.trashEmptyHandler(), jobPerm, http.MethodPost, "/api/trash/empty", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("esvaziar: %d %s", rec.Code, rec.Body)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &job)
	if done := waitJob(t, st, job.ID); done.Status != jobs.StatusDone {
		t.Fatalf("job esvaziar: %+v", done)
	}
	if resp := listTrash(t, st, mgr, jobPerm); len(resp.Items) != 0 {
		t.Fatalf("lixeira não vazia: %+v", resp.Items)
	}
	entries, _ := os.ReadDir(filepath.Join(scope, ".minhanuvem-lixeira"))
	if len(entries) != 0 {
		t.Fatalf("conteúdo residual na lixeira: %v", entries)
	}

	// Cliente não forja exclusão permanente pela API pública de jobs:
	// permanent/trashID são limpos e apagar caminho da lixeira é proibido.
	writeScope(t, scope, "z.txt", "z")
	rec = postJob(t, st, mgr, jobPerm, `{"action":"delete","items":[{"src":"/z.txt","permanent":true,"trashID":"abc"}]}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("delete z: %d %s", rec.Code, rec.Body)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &job)
	if done := waitJob(t, st, job.ID); done.Status != jobs.StatusDone || done.Items[0].Permanent {
		t.Fatalf("permanent forjado não foi limpo: %+v", done.Items)
	}
	if resp := listTrash(t, st, mgr, jobPerm); len(resp.Items) != 1 {
		t.Fatal("z.txt deveria estar na lixeira, não excluído de vez")
	}
	rec = postJob(t, st, mgr, jobPerm, `{"action":"delete","items":[{"src":"/.minhanuvem-lixeira"}]}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("apagar a própria lixeira: %d", rec.Code)
	}
}
