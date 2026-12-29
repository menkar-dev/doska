package web

import (
	_ "embed"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// The hook's only address: it opens with a repository token and nothing else does.
const gitReportPath = apiV1 + "/git/report"

const gitReportMax = 1 << 20

// accepted reports per repository: a long queue or a big rebase goes through at once, a loop does not
const (
	gitBurst  = 300
	gitRefill = 2 * time.Second
)

//go:embed gitscript/doska-git.sh
var gitScript string

// quoted into a shell script: nothing a shell could read as its own
var gitBaseRe = regexp.MustCompile(`^https?://[A-Za-z0-9._\-\[\]:]+(/[A-Za-z0-9._~\-]+)*$`)

// PublicURL checks the address the hook script reports to; empty stays empty.
func PublicURL(v string) (string, error) {
	v = strings.TrimRight(strings.TrimSpace(v), "/")
	if v == "" {
		return "", nil
	}
	if u, err := url.Parse(v); err != nil || u.User != nil || !gitBaseRe.MatchString(v) {
		return "", errors.New("PUBLIC_URL must look like https://board.example.com")
	}
	return v, nil
}

func (a *app) routesGit(mux *router, c Config) {
	mux.api("GET /projects/{key}/git/repos", a.apiGitRepos)
	mux.api("POST /projects/{key}/git/repos", a.apiGitConnect)
	mux.api("DELETE /projects/{key}/git/repos/{id}", a.apiGitRemove)
	mux.api("PUT /projects/{key}/git/repos/{id}/remote", a.apiGitReadSuggested)
	mux.api("GET /git/servers", a.apiGitServers)
	mux.api("PUT /git/servers/{server}/token", a.apiGitTokenSave)
	mux.api("DELETE /git/servers/{server}/token", a.apiGitTokenDrop)
	mux.api("POST /git/servers/{server}/check", a.apiGitTokenCheck)
	mux.api("GET /projects/{key}/git/script", func(w http.ResponseWriter, r *http.Request) {
		if err := a.svc.Git().Require(r.Context(), r.PathValue("key")); err != nil {
			writeErr(w, r, err)
			return
		}
		base := c.PublicURL
		if base == "" {
			base = "http://" + r.Host
			if c.secure(r) {
				base = "https://" + r.Host
			}
		}
		if !gitBaseRe.MatchString(base) {
			writeErr(w, r, i18n.Invalid("err.git.address"))
			return
		}
		w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="doska-git.sh"`)
		io.WriteString(w, strings.Replace(strings.ReplaceAll(gitScript, "\r\n", "\n"), "__DOSKA_URL__", base, 1))
	})
}

func (a *app) apiGitRepos(w http.ResponseWriter, r *http.Request) {
	v, err := a.svc.Git().List(r.Context(), r.PathValue("key"))
	reply(w, r, http.StatusOK, v, err)
}

// With "repo" a repository of a git server is added; without it a token for the hook script is made.
func (a *app) apiGitConnect(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in struct {
		Repo   string `json:"repo"`
		Server string `json:"server"`
		Token  string `json:"token"`
		Author string `json:"author"`
	}
	if r.ContentLength != 0 {
		if err := readJSON(r, &in); err != nil {
			writeErr(w, r, err)
			return
		}
	}
	if in.Author == "" {
		in.Author = r.URL.Query().Get("author")
	}
	if in.Repo == "" {
		v, err := a.svc.Git().Connect(r.Context(), r.PathValue("key"), in.Author)
		reply(w, r, http.StatusCreated, v, err)
		return
	}
	id, err := a.svc.Git().Add(r.Context(), r.PathValue("key"), in.Server, in.Repo, in.Token, in.Author)
	reply(w, r, http.StatusCreated, map[string]int64{"id": id}, err)
}

func (a *app) apiGitRemove(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		err = i18n.NotFound("err.nf.git_repo", 0)
	} else {
		err = a.svc.Git().Remove(r.Context(), r.PathValue("key"), id, r.URL.Query().Get("author"))
	}
	reply(w, r, http.StatusOK, map[string]bool{"ok": true}, err)
}

func (a *app) apiGitReadSuggested(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		err = i18n.NotFound("err.nf.git_repo", 0)
	} else {
		err = a.svc.Git().ReadSuggested(r.Context(), r.PathValue("key"), id, r.URL.Query().Get("author"))
	}
	reply(w, r, http.StatusOK, map[string]bool{"ok": true}, err)
}

func (a *app) apiGitServers(w http.ResponseWriter, r *http.Request) {
	v, err := a.svc.Git().Servers(r.Context())
	reply(w, r, http.StatusOK, map[string]any{"items": v}, err)
}

// the token goes in and never comes back out
func (a *app) apiGitTokenSave(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token  string `json:"token"`
		Author string `json:"author"`
	}
	err := readJSON(r, &in)
	if err == nil {
		err = a.svc.Git().SetToken(r.Context(), r.PathValue("server"), in.Token, in.Author)
	}
	reply(w, r, http.StatusOK, map[string]bool{"ok": true}, err)
}

func (a *app) apiGitTokenDrop(w http.ResponseWriter, r *http.Request) {
	err := a.svc.Git().DropToken(r.Context(), r.PathValue("server"), r.URL.Query().Get("author"))
	reply(w, r, http.StatusOK, map[string]bool{"ok": true}, err)
}

func (a *app) apiGitTokenCheck(w http.ResponseWriter, r *http.Request) {
	err := a.svc.Git().CheckToken(r.Context(), r.PathValue("server"))
	reply(w, r, http.StatusOK, map[string]bool{"ok": true}, err)
}

func (a *app) gitReportRoutes(c Config) *recMux {
	mux := &recMux{ServeMux: http.NewServeMux()}
	pace := NewLimiter(gitBurst, gitRefill)
	mux.HandleFunc("POST "+gitReportPath, func(w http.ResponseWriter, r *http.Request) {
		token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		token = strings.TrimSpace(token)
		refuse := func() {
			if c.Limiter != nil && !c.Limiter.Acquire(limitKey(c.clientIP(r))) {
				tooMany(w, r)
				return
			}
			w.Header().Set("WWW-Authenticate", `Bearer realm="doska"`)
			writeKey(w, r, http.StatusUnauthorized, "err.git.token")
		}
		fail := func(err error) {
			if errors.Is(err, issue.ErrGitRevoked) {
				refuse()
				return
			}
			writeErr(w, r, err)
		}
		// the token first: a stranger learns nothing past 401
		if err := a.svc.Git().Authenticate(r.Context(), token); err != nil {
			fail(err)
			return
		}
		// the public half of the token names the repository
		if !pace.Acquire(token[:strings.LastIndexByte(token, '_')]) {
			tooMany(w, r)
			return
		}
		if ct, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); strings.TrimSpace(ct) != "text/plain" {
			writeErr(w, r, i18n.ErrUnsupportedMedia)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, gitReportMax))
		if err != nil {
			writeKey(w, r, http.StatusRequestEntityTooLarge, "err.git.report")
			return
		}
		in, ok := parseGitReport(string(body))
		if !ok {
			writeErr(w, r, i18n.Invalid("err.git.report"))
			return
		}
		if err := a.svc.Git().Report(r.Context(), token, in); err != nil {
			log.Printf("git report: %v", err)
			fail(err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

// only the exact path: any other spelling falls through to requireAuth
func gitGate(mux http.Handler, next http.Handler) http.Handler {
	inner := reqLang(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.EscapedPath() != gitReportPath {
			next.ServeHTTP(w, r)
			return
		}
		inner.ServeHTTP(w, r)
	})
}

// "doska-git 1", "name value" lines, an empty line, then commits "sha\x1fauthor\x1fdate\x1fmessage\x1e". Plain text, so
// that a shell script writes it without quoting anything.
func parseGitReport(body string) (issue.GitReport, bool) {
	var in issue.GitReport
	head, commits, found := strings.Cut(body, "\n\n")
	if !found {
		head = strings.TrimSuffix(body, "\n")
	}
	lines := strings.Split(head, "\n")
	if lines[0] != "doska-git 1" {
		return in, false
	}
	for _, line := range lines[1:] {
		name, value, _ := strings.Cut(line, " ")
		switch name {
		case "repo":
			in.Repo = value
		case "host":
			in.Host = value
		case "github":
			in.GitHub = value
		case "branch":
			in.Branch = value
		case "own":
			in.Own = value == "1"
		case "deleted":
			in.Deleted = append(in.Deleted, value)
		case "gone":
			in.Gone = append(in.Gone, value)
		}
	}
	for _, rec := range strings.Split(commits, "\x1e") {
		f := strings.SplitN(strings.TrimLeft(rec, "\n\x00"), "\x1f", 4)
		if len(f) != 4 {
			continue
		}
		in.Commits = append(in.Commits, issue.GitReported{SHA: f[0], Author: f[1], At: f[2], Message: f[3]})
		if len(in.Commits) > issue.GitMaxCommits {
			break
		}
	}
	return in, true
}
