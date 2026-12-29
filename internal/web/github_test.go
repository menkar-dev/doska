package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/github"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

const (
	hubToken = "github_pat_11AAAAAAA0abcdefghijklmnopqrstuvwxyz0123456789"
	hubKey   = "test-key-test-key-test-key-test-key"
)

// hubStub stands for api.github.com: it answers GET only, to one token.
type hubStub struct {
	calls, unchanged atomic.Int32
	mode             atomic.Value // "", "token", "limit"
	pulls            atomic.Value // json
}

func (h *hubStub) start(t *testing.T) string {
	h.mode.Store("")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.calls.Add(1)
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+hubToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch h.mode.Load() {
		case "token":
			w.WriteHeader(http.StatusUnauthorized)
			return
		case "limit":
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10))
			w.WriteHeader(http.StatusForbidden)
			return
		}
		body := ""
		switch {
		case r.URL.Path == "/repos/lydia/greenhouse-api/pulls":
			body = h.pulls.Load().(string)
		case r.URL.Path == "/repos/lydia/greenhouse-api/actions/runs" && strings.HasPrefix(r.URL.Query().Get("head_sha"), "b"):
			body = `{"workflow_runs":[{"workflow_id":1,"status":"completed","conclusion":"failure"}]}`
		case r.URL.Path == "/repos/lydia/greenhouse-api/actions/runs" && strings.HasPrefix(r.URL.Query().Get("head_sha"), "c"):
			body = `{"workflow_runs":[{"workflow_id":1,"status":"in_progress"}]}`
		case r.URL.Path == "/repos/lydia/greenhouse-api/actions/runs":
			// the older run of the workflow failed: it no longer counts
			body = `{"workflow_runs":[{"workflow_id":1,"status":"completed","conclusion":"success"},{"workflow_id":1,"status":"completed","conclusion":"failure"}]}`
		case strings.HasSuffix(r.URL.Path, "/status"):
			// a token without the permission
			w.WriteHeader(http.StatusForbidden)
			return
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		etag := fmt.Sprintf(`"%d"`, len(body))
		if r.Header.Get("If-None-Match") == etag {
			h.unchanged.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		fmt.Fprint(w, body)
	}))
	t.Cleanup(s.Close)
	return s.URL
}

func hubPull(n int, state, merged, title, branch, repo, sha string) string {
	at := "null"
	if merged != "" {
		at = `"` + merged + `"`
	}
	return fmt.Sprintf(`{"number":%d,"state":%q,"merged_at":%s,"title":%q,"head":{"ref":%q,"sha":%q,"repo":{"full_name":%q}}}`,
		n, state, at, title, branch, sha, repo)
}

func TestGitHubPulls(t *testing.T) {
	e := newOneProject(t)
	one, alien := e.card(t, "infra", "one"), e.card(t, "zebra", "walrus one")
	handle := func(id int64) string {
		var key string
		store.Must(t, e.st.DB.QueryRow(fmt.Sprintf(`SELECT p.prefix || '-' || t.seq FROM tasks t JOIN projects p ON p.key = t.project WHERE t.id = %d`, id)).Scan(&key))
		return key
	}
	k, kz := handle(one), handle(alien)
	stub := &hubStub{}
	svc := service.New(e.st)
	svc.Git().UseGitHub(github.New(stub.start(t)), hubKey)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	store.Must(t, err)
	h, err := NewHandler(e.st, svc, nil, Config{AllowedHosts: []string{ln.Addr().String()}})
	store.Must(t, err)
	srv := httptest.NewUnstartedServer(h)
	srv.Listener.Close()
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	const at = "/api/v1/projects/infra/git/github"

	// a classic token may write to repositories
	admin.want(t, "PUT", at, map[string]any{"token": "ghp_abcdefghijklmnopqrstuvwxyz0123456789"}, 400)
	// the board without a key keeps nothing
	if code, _ := e.admin.do(t, "PUT", "/api/v1/projects/infra/git/github", map[string]any{"token": hubToken}); code != 400 {
		t.Fatalf("saved without a key: %d", code)
	}
	admin.want(t, "PUT", at, map[string]any{"token": hubToken}, 200)
	var sealed string
	store.Must(t, e.st.DB.QueryRow(`SELECT token FROM git_github WHERE project = 'infra'`).Scan(&sealed))
	if strings.Contains(sealed, hubToken[11:]) || e.count(t, `SELECT COUNT(*) FROM audit WHERE text LIKE '%github_pat%'`) != 0 {
		t.Fatal("the token is stored as is")
	}
	if _, err := issue.OpenGitHubToken(hubKey, "zebra", sealed); err == nil {
		t.Fatal("the token opens for another project")
	}
	if got, err := issue.OpenGitHubToken(hubKey, "infra", sealed); err != nil || got != hubToken {
		t.Fatalf("open: %v", err)
	}

	var v struct{ Token string }
	store.Must(t, json.Unmarshal(admin.want(t, "POST", "/api/v1/projects/infra/git/repos", map[string]any{}, 201), &v))
	report := func(remote string) {
		if code, out := gitPost(t, srv.URL, v.Token, gitMsg("greenhouse-api", "", false, []string{"github " + remote})); code != 204 {
			t.Fatalf("report: %d %s", code, out)
		}
	}
	report("lydia/..")
	report("lydia/greenhouse-api")
	report("someone/else") // the first one stays

	sha := strings.Repeat("a", 40)
	stub.pulls.Store("[" + strings.Join([]string{
		hubPull(58, "open", "", "Watering <script>x</script>", k+"-soil", "lydia/greenhouse-api", sha),
		hubPull(59, "open", "", "from a fork "+kz, "main", "stranger/greenhouse-api", sha),
		hubPull(60, "closed", "2026-12-28T10:00:00Z", k+" first try", "old", "lydia/greenhouse-api", sha),
		hubPull(61, "open", "", "nothing named", "main", "lydia/greenhouse-api", sha),
	}, ",") + "]")
	ctx := context.Background()
	svc.Git().Poll(ctx)
	if n := e.count(t, `SELECT COUNT(*) FROM git_pulls`); n != 2 {
		t.Fatalf("kept %d pull requests", n)
	}

	var card struct {
		PullState string `json:"pull_state"`
		Git       []struct {
			StaleAt string `json:"pull_requests_as_of"`
			Pulls   []struct {
				Number       int
				State, Tests string
			} `json:"pull_requests"`
		}
	}
	read := func() []byte {
		raw := admin.want(t, "GET", "/api/v1/issues/"+k, nil, 200)
		card.Git, card.PullState = nil, ""
		store.Must(t, json.Unmarshal(raw, &card))
		return raw
	}
	raw := read()
	if card.PullState != "passed" || len(card.Git) != 1 || len(card.Git[0].Pulls) != 2 || card.Git[0].StaleAt != "" {
		t.Fatalf("card: %s", raw)
	}
	if p := card.Git[0].Pulls[1]; p.Number != 58 || p.State != "open" || p.Tests != "passed" {
		t.Fatalf("pull: %s", raw)
	}
	if !strings.Contains(string(raw), "https://github.com/lydia/greenhouse-api/pull/58/checks") {
		t.Fatalf("link: %s", raw)
	}
	if ok, text := mcpTool(t, e.srv, e.actors[0].token, "get_task", map[string]any{"id": k}); !ok || !strings.Contains(text, "pull/58") {
		t.Fatalf("get_task: %s", text)
	}
	page := string(admin.want(t, "GET", "/browse/"+k, nil, 200))
	if strings.Contains(page, "<script>x") || !strings.Contains(page, "Tests passed") || !strings.Contains(page, "#58") {
		t.Fatal("the page does not show the pull request as it should")
	}
	for jql, want := range map[string]int{"pr = open": 1, "pr = merged": 1, "pr = closed": 0, "pr is not empty": 1, "pr in (closed, merged)": 1} {
		var found struct{ Items []struct{ ID int64 } }
		store.Must(t, json.Unmarshal(admin.want(t, "GET", "/api/v1/search?jql="+strings.ReplaceAll(jql, " ", "%20"), nil, 200), &found))
		if len(found.Items) != want {
			t.Errorf("%s: %d, want %d", jql, len(found.Items), want)
		}
	}
	admin.want(t, "GET", "/api/v1/search?jql=pr%20%3D%20draft", nil, 400)

	// an unchanged answer is asked for conditionally
	svc.Git().Poll(ctx)
	if stub.unchanged.Load() == 0 {
		t.Fatal("no conditional requests")
	}
	settings := string(admin.want(t, "GET", at, nil, 200))
	if strings.Contains(settings, "github_pat") || !strings.Contains(settings, "lydia/greenhouse-api") || strings.Contains(settings, `"error"`) {
		t.Fatalf("settings: %s", settings)
	}
	if p := string(admin.want(t, "GET", "/settings/projects/infra", nil, 200)); strings.Contains(p, hubToken) || !strings.Contains(p, "stored, read only") {
		t.Fatal("the settings page")
	}

	// a refused token: the data stays, with its time
	stub.mode.Store("token")
	svc.Git().Poll(ctx)
	if s := string(admin.want(t, "GET", at, nil, 200)); !strings.Contains(s, `"error":"token"`) {
		t.Fatalf("settings: %s", s)
	}
	if raw := read(); card.Git[0].StaleAt == "" {
		t.Fatalf("stale: %s", raw)
	}

	// a spent limit is waited out
	stub.mode.Store("limit")
	svc.Git().Poll(ctx)
	stub.calls.Store(0)
	svc.Git().Poll(ctx)
	if n := stub.calls.Load(); n != 0 {
		t.Fatalf("%d requests during the limit", n)
	}

	// off: the token and the pull requests are gone, nothing is asked
	admin.want(t, "DELETE", at, nil, 200)
	stub.mode.Store("")
	svc.Git().Poll(ctx)
	if raw := read(); card.PullState != "" || e.count(t, `SELECT COUNT(*) FROM git_github`)+e.count(t, `SELECT COUNT(*) FROM git_pulls`) != 0 || stub.calls.Load() != 0 {
		t.Fatalf("after off: %s", raw)
	}

	// an archived project is left alone
	admin.want(t, "PUT", at, map[string]any{"token": hubToken}, 200)
	admin.want(t, "POST", "/api/v1/projects/infra/archive", map[string]any{"confirm": true}, 200)
	svc.Git().Poll(ctx)
	if n := stub.calls.Load(); n != 0 {
		t.Fatalf("%d requests for an archived project", n)
	}
	if code, out := admin.do(t, "DELETE", at, nil); code < 400 {
		t.Fatalf("off in an archived project: %d %s", code, out)
	}
}

func TestGitRemoteName(t *testing.T) {
	for _, v := range []string{"a/b", "Lydia-1/green.house_api"} {
		if !issue.GitRemote(v) {
			t.Errorf("%q refused", v)
		}
	}
	for _, v := range []string{"", "a", "a/..", "a/.", "../b", "a/b/c", "a/b?x=1", "a b/c", "a/b#"} {
		if issue.GitRemote(v) {
			t.Errorf("%q accepted", v)
		}
	}
}
