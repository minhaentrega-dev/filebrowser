package fbhttp

import (
	"log"
	"net/http"
	gopath "path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/filebrowser/filebrowser/v2/files"

	"github.com/tomasen/realip"

	"github.com/filebrowser/filebrowser/v2/rules"
	"github.com/filebrowser/filebrowser/v2/runner"
	"github.com/filebrowser/filebrowser/v2/settings"
	"github.com/filebrowser/filebrowser/v2/storage"
	"github.com/filebrowser/filebrowser/v2/users"
)

type handleFunc func(w http.ResponseWriter, r *http.Request, d *data) (int, error)

type data struct {
	*runner.Runner
	settings *settings.Settings
	server   *settings.Server
	store    *storage.Storage
	user     *users.User
	raw      interface{}

	// checkerPrefix is prepended to every path before evaluating rules. It is
	// set when the user's filesystem has been rebased onto a subdirectory (as
	// done for public shares), so that rules — which are relative to the user's
	// original scope — are still matched against the real path instead of the
	// rebased one. Empty for regular requests.
	checkerPrefix string
}

// Check implements rules.Checker.
func (d *data) Check(path string) bool {
	// A pasta da lixeira é interna: nunca aparece na listagem/busca e não é
	// acessível por nenhuma rota normal (só pelas rotas /api/trash).
	if isTrashPath(d.rulePath(path)) {
		return false
	}
	if d.user.HideDotfiles && rules.MatchHidden(d.rulePath(path)) {
		return false
	}
	if !d.CheckRules(path) {
		return false
	}
	// A symlink inside the scope may point at a path the rules deny.
	// Re-apply the rules to the resolved target.
	if resolved, ok := d.resolvedPath(path); ok && resolved != slashClean(path) {
		if isTrashPath(d.rulePath(resolved)) {
			return false
		}
		if d.user.HideDotfiles && rules.MatchHidden(d.rulePath(resolved)) {
			return false
		}
		if !d.CheckRules(resolved) {
			return false
		}
	}
	return true
}

// resolvedPath returns the virtual path a symlink chain ultimately points
// to, resolving the nearest existing ancestor for paths not yet created.
func (d *data) resolvedPath(path string) (string, bool) {
	if d.user == nil || d.user.Fs == nil {
		return "", false
	}
	base := files.BasePath(d.user.Fs)
	if base == nil {
		return "", false
	}
	root, err := base.RealPath("/")
	if err != nil {
		return "", false
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", false
	}
	real, err := base.RealPath(path)
	if err != nil {
		return "", false
	}
	rest := ""
	for {
		resolved, err := filepath.EvalSymlinks(real)
		if err == nil {
			rel, rerr := filepath.Rel(root, filepath.Join(resolved, rest))
			if rerr != nil || strings.HasPrefix(rel, "..") {
				return "", false
			}
			return "/" + filepath.ToSlash(rel), true
		}
		parent := filepath.Dir(real)
		if parent == real {
			return "", false
		}
		rest = filepath.Join(filepath.Base(real), rest)
		real = parent
	}
}

// CheckRules reports whether the global and user rules allow path. Unlike
// Check, it ignores HideDotfiles: hiding dotfiles is a display preference, so
// it must not stop a user from operating on a tree that contains one.
func (d *data) CheckRules(path string) bool {
	path = d.rulePath(path)

	allow := true
	for _, rule := range d.settings.Rules {
		if rule.Matches(path, d.server.CaseInsensitiveFs) {
			allow = rule.Allow
		}
	}

	for _, rule := range d.user.Rules {
		if rule.Matches(path, d.server.CaseInsensitiveFs) {
			allow = rule.Allow
		}
	}

	return allow
}

// rulePath canonicalizes path into the form the rules are written in.
func (d *data) rulePath(path string) string {
	// Rules are written as "/"-separated virtual paths, but callers hand us
	// paths built by the OS as well as ones taken from the request: afero.Walk
	// and filepath.Join use "\" on Windows, where the filesystem also treats it
	// as a separator. Canonicalize first so the authorization decision does not
	// depend on which separator the caller happened to use.
	path = slashClean(path)

	// When the filesystem has been rebased (e.g. a public share rooted at a
	// subdirectory), the incoming path is relative to that root. Resolve it
	// back to the user's original scope before matching rules, otherwise rules
	// targeting paths below the share root would be silently bypassed.
	if d.checkerPrefix != "" {
		path = gopath.Join(d.checkerPrefix, path)
	}

	return path
}

func handle(fn handleFunc, prefix string, store *storage.Storage, server *settings.Server) http.Handler {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for k, v := range globalHeaders {
			w.Header().Set(k, v)
		}

		settings, err := store.Settings.Get()
		if err != nil {
			log.Fatalf("ERROR: couldn't get settings: %v\n", err)
			return
		}

		status, err := fn(w, r, &data{
			Runner:   &runner.Runner{Enabled: server.EnableExec, Settings: settings},
			store:    store,
			settings: settings,
			server:   server,
		})

		if status >= 400 || err != nil {
			clientIP := realip.FromRequest(r)
			log.Printf("%s: %v %s %v", r.URL.Path, status, clientIP, err)
		}

		if status != 0 {
			txt := http.StatusText(status)
			if (status == http.StatusBadRequest || status == http.StatusPreconditionRequired) && err != nil {
				txt += " (" + err.Error() + ")"
			}
			http.Error(w, strconv.Itoa(status)+" "+txt, status)
			return
		}
	})

	return stripPrefix(prefix, handler)
}
