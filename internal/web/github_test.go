package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/github"
	"github.com/menkar-dev/doska/internal/github/githubtest"
	"github.com/menkar-dev/doska/internal/gitserver"
	"github.com/menkar-dev/doska/internal/gitserver/gitservertest"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

const (
	hubToken = githubtest.Token
	hubKey   = "test-key-test-key-test-key-test-key"
	hubRepo  = "lydia/greenhouse-api"
)

// gitHubBoard is a board with a stub GitHub: the project infra with one issue, a global administrator signed in.
type gitHubBoard struct {
	*oneProject
	world *gitservertest.World
	stub  *githubtest.Stub
	svc   *service.Service
	srv   *httptest.Server
	admin *sess
	key   string // the handle of the issue
}

func newGitHubBoard(t *testing.T) *gitHubBoard {
	t.Helper()
	e := newOneProject(t)
	b := &gitHubBoard{oneProject: e, world: gitservertest.New(githubtest.Token)}
	b.key = b.handle(t, e.card(t, "infra", "one"))
	b.stub = githubtest.Start(t, b.world)
	b.svc = service.New(e.st)
	b.svc.Git().UseServers(hubKey, github.New(b.stub.URL))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	store.Must(t, err)
	h, err := NewHandler(e.st, b.svc, Config{AllowedHosts: []string{ln.Addr().String()}})
	store.Must(t, err)
	b.srv = httptest.NewUnstartedServer(h)
	b.srv.Listener.Close()
	b.srv.Listener = ln
	b.srv.Start()
	t.Cleanup(b.srv.Close)
	b.admin = mustLogin(t, b.srv, "owner", "owner-password-1")
	return b
}

func (b *gitHubBoard) handle(t *testing.T, id int64) string {
	t.Helper()
	var key string
	store.Must(t, b.st.DB.QueryRow(fmt.Sprintf(`SELECT p.prefix || '-' || t.seq FROM tasks t JOIN projects p ON p.key = t.project WHERE t.id = %d`, id)).Scan(&key))
	return key
}

const gitRepos = "/api/v1/projects/infra/git/repos"

func (b *gitHubBoard) add(t *testing.T, repo, token string, code int) []byte {
	t.Helper()
	return b.admin.want(t, "POST", gitRepos, map[string]any{"repo": repo, "token": token}, code)
}

func (b *gitHubBoard) poll() { b.svc.Git().Poll(context.Background()) }

func (b *gitHubBoard) list(t *testing.T) *service.GitSettingsDTO {
	t.Helper()
	var v service.GitSettingsDTO
	store.Must(t, json.Unmarshal(b.admin.want(t, "GET", gitRepos, nil, 200), &v))
	return &v
}

type gitCard struct {
	PullState string               `json:"pull_state"`
	Git       []service.TaskGitDTO `json:"git"`
}

func (b *gitHubBoard) card(t *testing.T) gitCard {
	t.Helper()
	var c gitCard
	store.Must(t, json.Unmarshal(b.admin.want(t, "GET", "/api/v1/issues/"+b.key, nil, 200), &c))
	return c
}

func (b *gitHubBoard) set(fn func()) {
	b.world.Lock()
	defer b.world.Unlock()
	fn()
}

func branchOf(c gitCard, name string) *service.GitBranchDTO {
	for _, g := range c.Git {
		for i, br := range g.Branches {
			if br.Name == name {
				return &g.Branches[i]
			}
		}
	}
	return nil
}

func TestGitServerRepository(t *testing.T) {
	b := newGitHubBoard(t)
	alien := b.handle(t, b.oneProject.card(t, "zebra", "walrus one"))
	r := b.world.Repo(hubRepo, 150)
	named := b.key + "-soil"
	r.Branch(named, 1000, "second", "first")
	r.Branch("work", 2000, "tidy up", "for "+b.key, "about "+alien)
	r.Branch("other", 3000, "for "+alien)
	head := gitservertest.SHA(1001)
	r.Pulls = []gitservertest.Pull{
		{Number: 58, Title: "Watering <script>x</script>", State: gitserver.Open, Branch: named, Head: head},
		{Number: 59, Title: "from a fork " + b.key, State: gitserver.Open, Branch: "main", Head: head, Fork: true},
		{Number: 60, Title: b.key + " first try", State: gitserver.Merged, Branch: "old", Head: head},
		{Number: 61, Title: "for " + alien, State: gitserver.Open, Branch: "x", Head: head},
	}
	r.Tests[head] = gitserver.Passed

	// a classic token may write to repositories
	b.add(t, hubRepo, "ghp_abcdefghijklmnopqrstuvwxyz0123456789", 400)
	if code, _ := b.oneProject.admin.do(t, "POST", gitRepos, map[string]any{"repo": hubRepo, "token": hubToken}); code != 400 {
		t.Fatalf("added on a board without a key: %d", code)
	}
	for _, bad := range []string{"lydia/..", "https://gitlab.com/a/b", "a b/c"} {
		b.add(t, bad, hubToken, 400)
	}
	b.add(t, "lydia/grenhouse-web", hubToken, 400)
	b.add(t, "https://github.com/"+hubRepo+".git", "", 201)
	b.add(t, "Lydia/Greenhouse-API", "", 400)
	b.poll()

	c := b.card(t)
	if len(c.Git) != 1 || c.Git[0].Repo != "greenhouse-api" || len(c.Git[0].Branches) != 2 || c.PullState != "passed" {
		t.Fatalf("card: %+v", c)
	}
	if br := branchOf(c, named); br == nil || br.Total != 2 || len(br.Commits) != 2 || br.Commits[0].Title != "second" {
		t.Fatalf("the branch named after the issue: %+v", br)
	}
	if br := branchOf(c, "work"); br == nil || br.Total != 1 || br.Commits[0].Title != "for "+b.key {
		t.Fatalf("a branch named by a commit only: %+v", br)
	}
	if p := c.Git[0].Pulls; len(p) != 2 || p[0].Number != 60 || p[1].Number != 58 || p[1].Tests != "passed" ||
		p[1].ChecksURL != "https://github.com/"+hubRepo+"/pull/58/checks" {
		t.Fatalf("pulls: %+v", p)
	}
	if ok, text := mcpTool(t, b.srv, b.oneProject.actors[0].token, "get_task", map[string]any{"id": b.key}); !ok || !strings.Contains(text, named) {
		t.Fatalf("get_task: %s", text)
	}
	page := string(b.admin.want(t, "GET", "/browse/"+b.key, nil, 200))
	if strings.Contains(page, "<script>x") || !strings.Contains(page, "Tests passed") || !strings.Contains(page, "#58") || !strings.Contains(page, "2 commits") {
		t.Fatal("the page does not show the branch and the pull request as it should")
	}

	v := b.list(t)
	if len(v.Repos) != 1 || v.Repos[0].State != "ok" || v.Repos[0].Path != hubRepo || v.Repos[0].ReadAt == "" || v.Servers[0].Token != "common" {
		t.Fatalf("list: %+v", v)
	}
	// the token is stored sealed and never given back
	var sealed string
	store.Must(t, b.st.DB.QueryRow(`SELECT token FROM git_server_tokens`).Scan(&sealed))
	if strings.Contains(sealed, hubToken[11:]) || b.count(t, `SELECT COUNT(*) FROM audit WHERE text LIKE '%github_pat%'`) != 0 {
		t.Fatal("the token is stored as is")
	}
	if _, err := issue.OpenGitToken(hubKey, "infra", sealed); err == nil {
		t.Fatal("the token opens as a project's")
	}
	for _, at := range []string{gitRepos, "/settings/projects/infra", "/settings/workspace", "/api/v1/git/servers", "/api/v1/audit"} {
		code, out := b.admin.do(t, "GET", at, nil)
		if code == 200 && strings.Contains(string(out), hubToken) {
			t.Errorf("the token is shown by %s", at)
		}
	}

	// an unchanged repository costs nothing against the limit
	b.stub.Take()
	b.poll()
	if calls, unchanged, asked := b.stub.Take(); calls == 0 || calls != unchanged {
		t.Errorf("%d requests, %d unchanged: %v", calls, unchanged, asked)
	}

	// rewritten history: the commits follow the server
	b.set(func() { r.Branch(named, 1100, "rewritten") })
	b.poll()
	if br := branchOf(b.card(t), named); br == nil || br.Total != 1 || br.Commits[0].Title != "rewritten" {
		t.Fatalf("after a force push: %+v", br)
	}
	// merged and deleted: the history stays on the issue
	b.set(func() { r.Branches = r.Branches[:0] })
	b.poll()
	if br := branchOf(b.card(t), named); br == nil || br.Total != 1 {
		t.Fatalf("after the branch is deleted: %+v", br)
	}

	b.admin.want(t, "DELETE", fmt.Sprintf("%s/%d", gitRepos, v.Repos[0].ID), nil, 200)
	if c := b.card(t); len(c.Git) != 0 || b.count(t, `SELECT COUNT(*) FROM git_pulls`)+b.count(t, `SELECT COUNT(*) FROM git_heads`) != 0 {
		t.Fatalf("after removing: %+v", c)
	}
}

// A branch told by the hook and by the server is one, and the counts are the server's for a long one.
func TestGitHookAndServer(t *testing.T) {
	b := newGitHubBoard(t)
	r := b.world.Repo(hubRepo, 150)
	named := b.key + "-long"
	long := make([]string, 260)
	for i := range long {
		long[i] = fmt.Sprintf("step %d", 260-i)
	}
	r.Branch(named, 1000, long...)

	var v struct{ Token string }
	store.Must(t, json.Unmarshal(b.admin.want(t, "POST", gitRepos, map[string]any{}, 201), &v))
	pushed, local := gitservertest.SHA(1259), strings.Repeat("e", 40)
	report := func() {
		if code, out := gitPost(t, b.srv.URL, v.Token, gitMsg("gh-clone", named, true, []string{"github " + hubRepo},
			[2]string{pushed, "step 260"}, [2]string{local, "not pushed yet"})); code != 204 {
			t.Fatalf("report: %d %s", code, out)
		}
	}
	report()
	// the hook only names the repository: nothing is asked until an administrator says so
	b.admin.want(t, "PUT", "/api/v1/git/servers/github/token", map[string]any{"token": hubToken}, 200)
	b.stub.Take()
	b.poll()
	if _, _, asked := b.stub.Take(); len(asked) != 0 {
		t.Fatalf("asked for a suggestion: %v", asked)
	}
	list := b.list(t)
	if len(list.Repos) != 1 || list.Repos[0].Suggested != hubRepo || !slices.Equal(list.Repos[0].From, []string{"hook"}) {
		t.Fatalf("list: %+v", list.Repos)
	}
	b.admin.want(t, "PUT", fmt.Sprintf("/api/v1/projects/zebra/git/repos/%d/remote", list.Repos[0].ID), nil, 404)
	b.admin.want(t, "PUT", fmt.Sprintf("%s/%d/remote", gitRepos, list.Repos[0].ID), nil, 200)
	b.poll()
	report()
	c := b.card(t)
	if len(c.Git) != 1 || len(c.Git[0].Branches) != 1 {
		t.Fatalf("one branch: %+v", c.Git)
	}
	if br := c.Git[0].Branches[0]; br.Total != 260 || len(br.Commits) != gitShownInTest {
		t.Fatalf("counts: %d of %d", len(br.Commits), br.Total)
	}
	if n := b.count(t, `SELECT COUNT(*) FROM git_commits WHERE sha = '`+local+`'`); n != 1 {
		t.Fatal("the commit that is not pushed is gone")
	}
	list = b.list(t)
	if len(list.Repos) != 1 || !slices.Equal(list.Repos[0].From, []string{"server", "hook"}) {
		t.Fatalf("one row: %+v", list.Repos)
	}

	// added by path first, the hook named it later: still one row and one branch
	b2 := newGitHubBoard(t)
	r2 := b2.world.Repo(hubRepo, 3)
	r2.Branch(b2.key+"-x", 1000, "pushed")
	b2.add(t, hubRepo, hubToken, 201)
	b2.poll()
	store.Must(t, json.Unmarshal(b2.admin.want(t, "POST", gitRepos, map[string]any{}, 201), &v))
	if code, out := gitPost(t, b2.srv.URL, v.Token, gitMsg("gh-clone", b2.key+"-x", true, []string{"github " + hubRepo},
		[2]string{gitservertest.SHA(1000), "pushed"})); code != 204 {
		t.Fatalf("report: %d %s", code, out)
	}
	if list := b2.list(t); len(list.Repos) != 1 {
		t.Fatalf("one row: %+v", list.Repos)
	}
	if c := b2.card(t); len(c.Git) != 1 || len(c.Git[0].Branches) != 1 || c.Git[0].Branches[0].Total != 1 {
		t.Fatalf("one branch: %+v", c.Git)
	}
	b2.admin.want(t, "DELETE", fmt.Sprintf("%s/%d", gitRepos, b2.list(t).Repos[0].ID), nil, 200)
	if n := b2.count(t, `SELECT COUNT(*) FROM git_repos`); n != 0 {
		t.Fatalf("%d connections left", n)
	}
}

const gitShownInTest = 20

// The former token of a project works until the common one reads all its repositories, then goes.
func TestGitProjectTokenRetires(t *testing.T) {
	b := newGitHubBoard(t)
	old := hubToken
	b.world.Repo(hubRepo, 3).Branch(b.key+"-x", 1000, "one")
	b.world.Repo("lydia/greenhouse-app", 3)
	sealed, err := issue.SealGitToken(hubKey, "infra", old)
	store.Must(t, err)
	_, err = b.st.DB.Exec(`INSERT INTO git_project_tokens(project, token) VALUES ('infra', '` + sealed + `')`)
	store.Must(t, err)
	b.add(t, hubRepo, "", 201)
	b.add(t, "lydia/greenhouse-app", "", 201)
	b.poll()
	if c := b.card(t); len(c.Git) != 1 || b.list(t).Servers[0].Token != "own" {
		t.Fatalf("read with the project token: %+v", c)
	}

	// a common token that cannot read all of them: the old one stays and reads
	const common = "github_pat_common00000000000000000000"
	b.set(func() { b.world.Tokens[common] = []string{"lydia/greenhouse-app"} })
	b.admin.want(t, "PUT", "/api/v1/git/servers/github/token", map[string]any{"token": common}, 200)
	b.poll()
	if n := b.count(t, `SELECT COUNT(*) FROM git_project_tokens`); n != 1 {
		t.Fatal("the project token went though the common one is refused for it")
	}
	b.set(func() { b.world.Tokens[common] = nil; b.world.Denied[gitserver.PermRuns] = true })
	b.poll()
	if n := b.count(t, `SELECT COUNT(*) FROM git_project_tokens`); n != 1 {
		t.Fatal("the project token went though the common one lacks a permission")
	}
	b.set(func() { delete(b.world.Denied, gitserver.PermRuns) })
	b.poll()
	if n := b.count(t, `SELECT COUNT(*) FROM git_project_tokens`); n != 0 {
		t.Fatal("the project token is kept")
	}
	if n := b.count(t, `SELECT COUNT(*) FROM audit WHERE subject = 'project:infra' AND key = 'au.git_project_token_removed'`); n != 1 {
		t.Fatalf("audit: %d", n)
	}
	if v := b.list(t); v.Servers[0].Token != "common" || v.Repos[0].State != "ok" {
		t.Fatalf("list: %+v", v)
	}
}

func TestGitPermissionsAndFailures(t *testing.T) {
	b := newGitHubBoard(t)
	r := b.world.Repo(hubRepo, 3)
	r.Branch(b.key+"-x", 1000, "one")
	r.Pulls = []gitservertest.Pull{{Number: 1, Title: b.key, State: gitserver.Open, Branch: b.key + "-x", Head: gitservertest.SHA(1000)}}
	r.Tests[gitservertest.SHA(1000)] = gitserver.Passed
	b.world.Denied[gitserver.PermRuns] = true
	b.add(t, hubRepo, hubToken, 201)
	b.poll()
	v := b.list(t)
	if v.Repos[0].State != "no_tests" || len(v.Servers[0].Missing) != 1 || v.Servers[0].Missing[0].ID != "runs" || v.Servers[0].Missing[0].Name != "Actions" {
		t.Fatalf("list: %+v", v)
	}
	if c := b.card(t); len(c.Git) != 1 || len(c.Git[0].Pulls) != 1 || len(c.Git[0].Branches) != 1 {
		t.Fatalf("what can be read is shown: %+v", c)
	}
	if p := string(b.admin.want(t, "GET", "/settings/workspace", nil, 200)); !strings.Contains(p, "Something is missing") {
		t.Fatal("the workspace page")
	}
	b.set(func() { delete(b.world.Denied, gitserver.PermRuns) })
	b.admin.want(t, "POST", "/api/v1/git/servers/github/check", nil, 200)
	b.poll()
	if v := b.list(t); v.Repos[0].State != "ok" || len(v.Servers[0].Missing) != 0 {
		t.Fatalf("after the token is repaired: %+v", v)
	}

	b.set(func() { b.world.Denied[gitserver.PermBranches] = true; r.Branch(b.key+"-x", 1100, "two") })
	b.poll()
	if v := b.list(t); v.Repos[0].State != "no_branches" {
		t.Fatalf("no contents: %+v", v.Repos[0])
	}
	b.set(func() { delete(b.world.Denied, gitserver.PermBranches) })

	// a refused token: the data stays, with its time, and is not offered again at once
	b.set(func() { b.world.Mode = "token" })
	b.poll()
	v = b.list(t)
	if !v.Servers[0].Refused || v.Servers[0].AsOf == "" || v.Repos[0].State != "waiting" {
		t.Fatalf("refused: %+v", v)
	}
	if c := b.card(t); len(c.Git) != 1 || c.Git[0].StaleAt == "" {
		t.Fatalf("stale: %+v", c)
	}
	b.stub.Take()
	b.poll()
	if _, _, asked := b.stub.Take(); len(asked) != 0 {
		t.Fatalf("asked with a refused token: %v", asked)
	}

	// a spent limit is waited out
	b.set(func() { b.world.Mode = "" })
	b.admin.want(t, "PUT", "/api/v1/git/servers/github/token", map[string]any{"token": hubToken}, 200)
	b.set(func() { b.world.Mode = "limit" })
	b.poll()
	b.stub.Take()
	b.poll()
	if _, _, asked := b.stub.Take(); len(asked) != 0 {
		t.Fatalf("asked during the limit: %v", asked)
	}

	// the token deleted: nothing more is read, what was read stays
	b.set(func() { b.world.Mode = "" })
	b.admin.want(t, "DELETE", "/api/v1/git/servers/github/token", nil, 200)
	b.poll()
	if _, _, asked := b.stub.Take(); len(asked) != 0 {
		t.Fatalf("asked without a token: %v", asked)
	}
	if c := b.card(t); len(c.Git) != 1 {
		t.Fatalf("gone: %+v", c)
	}
}

// Only a global administrator sets the token; a project administrator adds repositories to his project alone.
func TestGitServerAccess(t *testing.T) {
	b := newGitHubBoard(t)
	b.world.Repo(hubRepo, 3)
	b.admin.want(t, "PUT", "/api/v1/git/servers/github/token", map[string]any{"token": hubToken}, 200)
	member := b.oneProject.actors[0].token
	for _, req := range [][2]string{{"PUT", "/api/v1/git/servers/github/token"}, {"DELETE", "/api/v1/git/servers/github/token"},
		{"POST", "/api/v1/git/servers/github/check"}, {"GET", "/api/v1/git/servers"}} {
		if code, out := withToken(t, b.srv, member, req[0], req[1], map[string]any{"token": hubToken}); code != 403 {
			t.Errorf("%s %s by a project administrator: %d %s", req[0], req[1], code, out)
		}
	}
	if code, out := withToken(t, b.srv, member, "POST", gitRepos, map[string]any{"repo": hubRepo, "token": hubToken}); code != 403 {
		t.Errorf("a token set with a repository: %d %s", code, out)
	}
	if code, out := withToken(t, b.srv, member, "POST", gitRepos, map[string]any{"repo": hubRepo}); code != 201 {
		t.Errorf("added by the administrator of the project: %d %s", code, out)
	}
	if code, _ := withToken(t, b.srv, member, "POST", "/api/v1/projects/zebra/git/repos", map[string]any{"repo": hubRepo}); code != 404 {
		t.Errorf("added to a hidden project: %d", code)
	}
}

// A token of the board is set, deleted and checked by a person only.
func TestGitTokenNeedsAPerson(t *testing.T) {
	routes := [][2]string{{"PUT", "/api/v1/git/servers/github/token"}, {"DELETE", "/api/v1/git/servers/github/token"},
		{"POST", "/api/v1/git/servers/github/check"}}
	refused := func(t *testing.T, name string, req func(method, path string) (int, []byte)) {
		t.Helper()
		for _, r := range routes {
			if code, out := req(r[0], r[1]); code != 403 {
				t.Errorf("%s, %s %s: %d %s", name, r[0], r[1], code, out)
			}
		}
	}
	body := map[string]any{"token": githubtest.Token}

	t.Run("shared token and agents", func(t *testing.T) {
		srv, st := usersServer(t, "infra")
		admin := mustLogin(t, srv, "owner", "owner-password-1")
		if code, out := asAgent(t, srv, "POST", "/api/tasks", map[string]any{"title": "x", "project": "infra", "author": "bot-git"}); code != 201 {
			t.Fatal(code, string(out))
		}
		agent := issueToken(t, admin, userByAuthor(t, admin, "bot-git").ID)
		for name, token := range map[string]string{"the shared token": usersToken, "an agent token": agent.Token} {
			refused(t, name, func(method, path string) (int, []byte) { return withToken(t, srv, token, method, path, body) })
		}
		ctx := service.WithAgentSession(service.WithPrincipal(service.WithActor(context.Background(),
			service.Actor{Via: service.ViaREST}), &service.Principal{Admin: true}), 1)
		if service.CanManageTokens(ctx) {
			t.Error("an agent session manages tokens")
		}
		_ = st
	})

	t.Run("open mode", func(t *testing.T) {
		st, err := store.OpenMem(t, time.Hour)
		store.Must(t, err)
		t.Cleanup(func() { st.Close() })
		h, err := newEnrollingHandler(st, Config{noAuth: true, AllowedHosts: []string{"*"}})
		store.Must(t, err)
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		refused(t, "open mode", func(method, path string) (int, []byte) { return withToken(t, srv, "", method, path, body) })
	})
}

// A renamed branch is shown under its new name only; one the hook alone reported stays.
func TestGitRenamedBranch(t *testing.T) {
	b := newGitHubBoard(t)
	r := b.world.Repo(hubRepo, 3)
	r.Branch(b.key+"-old", 1000, "one")
	r.Branch("other", 2000, "names "+b.key)
	b.add(t, hubRepo, githubtest.Token, 201)
	b.poll()
	var token struct{ Token string }
	store.Must(t, json.Unmarshal(b.admin.want(t, "POST", gitRepos, map[string]any{}, 201), &token))
	if code, out := gitPost(t, b.srv.URL, token.Token, gitMsg("greenhouse-api", b.key+"-local", true, []string{"github " + hubRepo},
		[2]string{gitservertest.SHA(9000), "local"})); code != 204 {
		t.Fatal(code, string(out))
	}
	b.set(func() { r.Branches[0].Name = b.key + "-new" })
	b.poll()
	var names []string
	rows, err := b.st.DB.Query(`SELECT branch FROM git_branches UNION SELECT branch FROM git_commits ORDER BY 1`)
	store.Must(t, err)
	defer rows.Close()
	for rows.Next() {
		var n string
		store.Must(t, rows.Scan(&n))
		names = append(names, n)
	}
	want := []string{b.key + "-local", b.key + "-new", "other"}
	if !slices.Equal(names, want) {
		t.Errorf("branches %v, want %v", names, want)
	}
	if n := b.count(t, fmt.Sprintf(`SELECT COUNT(*) FROM git_commits WHERE branch = '%s-new'`, b.key)); n != 1 {
		t.Errorf("commits of the new name: %d", n)
	}
}

// The requests for 20 repositories with 10 branches each: with 5 open pull requests (the card's case) and with 100.
func TestGitRequestBudget(t *testing.T) {
	for _, c := range []struct {
		pulls, first, idle, active int
	}{{5, 800, 300, 80}, {100, 1600, 700, 200}} {
		t.Run(fmt.Sprintf("%d pull requests", c.pulls), func(t *testing.T) { gitBudget(t, c.pulls, c.first, c.idle, c.active) })
	}
}

func gitBudget(t *testing.T, pulls, firstMax, idleMax, activeMax int) {
	b := newGitHubBoard(t)
	// an issue keeps 20 pull requests of a repository: enough issues that each pull request is kept
	keys := []string{b.key}
	for i := 1; i < 5; i++ {
		keys = append(keys, b.handle(t, b.oneProject.card(t, "infra", fmt.Sprintf("issue %d", i))))
	}
	var repos []*gitservertest.Repo
	for i := range 20 {
		r := b.world.Repo(fmt.Sprintf("lydia/repo-%d", i), 150)
		for n := range 10 {
			r.Branch(fmt.Sprintf("feature-%d", n), 1000+100*n, "work")
		}
		for n := range pulls {
			r.Pulls = append(r.Pulls, gitservertest.Pull{Number: n + 1, Title: keys[n%len(keys)], State: gitserver.Open, Branch: fmt.Sprintf("feature-%d", n%10),
				Head: gitservertest.SHA(1000 + 100*(n%10))})
		}
		repos = append(repos, r)
		b.add(t, fmt.Sprintf("lydia/repo-%d", i), githubtest.Token, 201)
	}
	round := func(name string) (int, int) {
		b.stub.Take()
		b.poll()
		calls, unchanged, _ := b.stub.Take()
		t.Logf("%s: %d requests, %d counted against the limit", name, calls, calls-unchanged)
		return calls, calls - unchanged
	}
	b.stub.Take()
	if _, counted := round("first reading"); counted > firstMax {
		t.Errorf("first reading: %d", counted)
	}
	round("second")
	round("third")
	round("fourth")
	if calls, counted := round("nothing changed"); counted != 0 || calls > idleMax {
		t.Errorf("idle: %d requests, %d counted", calls, counted)
	}
	b.set(func() {
		for _, r := range repos {
			r.Branch("feature-7", 5000, "more", "work")
		}
	})
	if _, counted := round("one branch moved in each"); counted > activeMax {
		t.Errorf("one moved branch: %d", counted)
	}
}

func TestGitHubForks(t *testing.T) {
	b := newGitHubBoard(t)
	r := b.world.Repo(hubRepo, 3)
	for n := 10; n < 40; n++ {
		r.Pulls = append(r.Pulls, gitservertest.Pull{Number: n, Title: b.key, State: gitserver.Open, Branch: "x", Head: gitservertest.SHA(1)})
	}
	b.add(t, hubRepo, hubToken, 201)
	b.poll()
	if n := b.count(t, `SELECT COUNT(*) FROM git_pull_links`); n != 20 || b.count(t, `SELECT MIN(number) FROM git_pulls`) != 20 {
		t.Fatalf("kept %d per issue", n)
	}
}

func TestGitHubOpenPullLeavesTheList(t *testing.T) {
	b := newGitHubBoard(t)
	r := b.world.Repo(hubRepo, 3)
	pull := gitservertest.Pull{Number: 1, Title: b.key, State: gitserver.Open, Branch: "x", Head: gitservertest.SHA(1)}
	two := pull
	two.Number = 2
	r.Pulls = []gitservertest.Pull{pull, two}
	b.add(t, hubRepo, hubToken, 201)
	b.poll()
	// 1 is closed and no longer in the list; 2 is gone
	pull.State, pull.Unlisted = gitserver.Closed, true
	b.set(func() { r.Pulls = []gitservertest.Pull{pull} })
	b.poll()
	var numbers, state string
	store.Must(t, b.st.DB.QueryRow(`SELECT CAST(number AS TEXT), state FROM git_pulls`).Scan(&numbers, &state))
	if numbers != "1" || state != "closed" || b.count(t, `SELECT COUNT(*) FROM git_pulls`) != 1 {
		t.Fatalf("left: #%s %s", numbers, state)
	}
}

func TestGitArchivedProject(t *testing.T) {
	b := newGitHubBoard(t)
	b.world.Repo(hubRepo, 3)
	b.add(t, hubRepo, hubToken, 201)
	b.admin.want(t, "POST", "/api/v1/projects/infra/archive", map[string]any{"confirm": true}, 200)
	b.stub.Take()
	b.poll()
	if _, _, asked := b.stub.Take(); len(asked) != 0 {
		t.Fatalf("asked for an archived project: %v", asked)
	}
	if code, out := b.admin.do(t, "POST", gitRepos, map[string]any{"repo": "a/b"}); code != http.StatusBadRequest && code != http.StatusNotFound && code != http.StatusConflict {
		t.Fatalf("added to an archived project: %d %s", code, out)
	}
}

func TestGitStopWaitsForThePoll(t *testing.T) {
	asked, dropped := make(chan struct{}, 1), make(chan struct{})
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		<-r.Context().Done()
		close(dropped)
	}))
	t.Cleanup(hang.Close)
	b := newGitHubBoard(t)
	b.world.Repo(hubRepo, 3)
	b.add(t, hubRepo, hubToken, 201)
	b.svc.Git().UseServers(hubKey, github.New(hang.URL))
	ctx, cancel := context.WithCancel(context.Background())
	done := b.svc.Git().Start(ctx)
	<-asked
	select {
	case <-done:
		t.Fatal("stopped with a request in flight")
	default:
	}
	cancel()
	<-done
	<-dropped
}
