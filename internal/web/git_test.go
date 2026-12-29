package web

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

const (
	shaA = "a41f9c2000000000000000000000000000000001"
	shaB = "7be03d8000000000000000000000000000000002"
	shaC = "e95c1b4000000000000000000000000000000003"
)

func gitMsg(repo, branch string, own bool, extra []string, commits ...[2]string) string {
	o := "0"
	if own {
		o = "1"
	}
	out := fmt.Sprintf("doska-git 1\nrepo %s\nhost lydia-laptop\nbranch %s\nown %s\n", repo, branch, o)
	for _, x := range extra {
		out += x + "\n"
	}
	if len(commits) > 0 {
		out += "\n"
	}
	for _, c := range commits {
		out += c[0] + "\x1fLydia\x1f2026-12-28T10:00:00+03:00\x1f" + c[1] + "\x1e\n"
	}
	return out
}

func gitPost(t *testing.T, base, token, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest("POST", base+"/api/v1/git/report", strings.NewReader(body))
	store.Must(t, err)
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	store.Must(t, err)
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(out)
}

func gitConnect(t *testing.T, e *oneProject, project string) (int64, string) {
	t.Helper()
	var v struct {
		ID    int64
		Token string
	}
	store.Must(t, json.Unmarshal(e.admin.want(t, "POST", "/api/v1/projects/"+project+"/git/repos", map[string]any{}, 201), &v))
	if !strings.HasPrefix(v.Token, "dsg_") {
		t.Fatalf("token %q", v.Token)
	}
	return v.ID, v.Token
}

func TestGitReport(t *testing.T) {
	e := newOneProject(t)
	one, two := e.card(t, "infra", "one"), e.card(t, "infra", "two")
	alien := e.card(t, "zebra", "walrus one")
	handle := func(id int64) string {
		var key string
		store.Must(t, e.st.DB.QueryRow(fmt.Sprintf(`SELECT p.prefix || '-' || t.seq FROM tasks t JOIN projects p ON p.key = t.project WHERE t.id = %d`, id)).Scan(&key))
		return key
	}
	k1, k2, kz := handle(one), handle(two), handle(alien)
	repoID, token := gitConnect(t, e, "infra")

	stored := e.count(t, fmt.Sprintf(`SELECT COUNT(*) FROM git_repos WHERE hash = '%s' OR prefix = '%s'`, token, token))
	if stored != 0 || e.count(t, fmt.Sprintf(`SELECT COUNT(*) FROM audit WHERE text LIKE '%%%s%%'`, token[17:])) != 0 {
		t.Fatal("the token is stored as is")
	}
	for _, bad := range []string{"", "dsg_000000000000_" + strings.Repeat("0", 64), token[:len(token)-1] + "x"} {
		if code, _ := gitPost(t, e.srv.URL, bad, gitMsg("greenhouse-api", "main", true, nil)); code != 401 {
			t.Fatalf("token %q: %d", bad, code)
		}
	}
	// the repository token opens nothing else
	if code, _ := withToken(t, e.srv, token, "GET", "/api/v1/issues", nil); code != 401 {
		t.Fatalf("issues with a repository token: %d", code)
	}

	// the branch names one issue, a commit names it, another and a foreign one
	message := gitMsg("greenhouse-api", strings.ToLower(k1)+"-soil", true, nil,
		[2]string{shaA, "Threshold <script>alert(1)</script>\n\nalso " + k2 + " and " + kz},
		[2]string{shaB, "Valve"})
	for range 2 {
		if code, out := gitPost(t, e.srv.URL, token, message); code != 204 || out != "" {
			t.Fatalf("report: %d %s", code, out)
		}
	}
	links := func(task int64) int {
		return e.count(t, fmt.Sprintf(`SELECT COUNT(*) FROM git_commits WHERE task_id = %d`, task))
	}
	if links(one) != 2 || links(two) != 1 || links(alien) != 0 {
		t.Fatalf("links %d %d %d", links(one), links(two), links(alien))
	}
	if n := e.count(t, fmt.Sprintf(`SELECT COUNT(*) FROM git_branches WHERE task_id = %d`, alien)); n != 0 {
		t.Fatal("a branch on the foreign issue")
	}
	// a foreign key answers like a missing one
	code, out := gitPost(t, e.srv.URL, token, gitMsg("greenhouse-api", kz+"-x", true, nil, [2]string{shaC, kz}))
	code2, out2 := gitPost(t, e.srv.URL, token, gitMsg("greenhouse-api", "ZZ-999-x", true, nil, [2]string{shaC, "ZZ-999"}))
	if code != code2 || out != out2 || links(alien) != 0 {
		t.Fatalf("foreign %d %q, missing %d %q", code, out, code2, out2)
	}
	// the name is bound by the first report
	gitPost(t, e.srv.URL, token, gitMsg("other-name", "main", true, nil))
	if n := e.count(t, `SELECT COUNT(*) FROM git_repos WHERE name = 'greenhouse-api'`); n != 1 {
		t.Fatal("the repository was renamed")
	}

	var card struct {
		HasBranch bool `json:"has_branch"`
		Git       []struct {
			Repo     string
			Branches []struct {
				Name    string
				Total   int `json:"commits_total"`
				Commits []struct{ SHA, Title, Author, At string }
			}
		}
	}
	raw := e.admin.want(t, "GET", "/api/v1/issues/"+k1, nil, 200)
	store.Must(t, json.Unmarshal(raw, &card))
	if !card.HasBranch || len(card.Git) != 1 || card.Git[0].Repo != "greenhouse-api" || len(card.Git[0].Branches) != 1 || card.Git[0].Branches[0].Total != 2 {
		t.Fatalf("card: %s", raw)
	}
	if ok, text := mcpTool(t, e.srv, e.actors[0].token, "get_task", map[string]any{"id": k1}); !ok || !strings.Contains(text, shaA) {
		t.Fatalf("get_task: %s", text)
	}
	page := string(e.admin.want(t, "GET", "/browse/"+k1, nil, 200))
	if strings.Contains(page, "<script>alert") || !strings.Contains(page, "Threshold &lt;script&gt;") {
		t.Fatal("the commit title is not shown as text")
	}

	found := func(jql string) string {
		var v struct {
			Items []struct{ ID int64 }
		}
		raw := e.admin.want(t, "GET", "/api/v1/search?jql="+strings.ReplaceAll(jql, " ", "%20"), nil, 200)
		store.Must(t, json.Unmarshal(raw, &v))
		ids := map[int64]bool{}
		for _, i := range v.Items {
			ids[i.ID] = true
		}
		return fmt.Sprint(len(ids), ids[one], ids[two], ids[alien])
	}
	for jql, want := range map[string]string{
		"branch is not empty":                                 "2 true true false",
		"branch ~ SOIL":                                       "2 true true false",
		"branch = " + strings.ToLower(k1) + "-soil":           "2 true true false",
		"project = infra AND branch is empty AND key = " + k1: "0 false false false",
	} {
		if got := found(jql); got != want {
			t.Errorf("%s: %s, want %s", jql, got, want)
		}
	}

	// amend, a deleted branch with commits and one without
	gitPost(t, e.srv.URL, token, gitMsg("greenhouse-api", strings.ToLower(k1)+"-soil", true, []string{"gone " + shaB}))
	if links(one) != 1 {
		t.Fatalf("after gone: %d", links(one))
	}
	gitPost(t, e.srv.URL, token, gitMsg("greenhouse-api", k2+"-empty", true, nil))
	branches := func() int { return e.count(t, `SELECT COUNT(*) FROM git_branches`) }
	before := branches()
	gitPost(t, e.srv.URL, token, gitMsg("greenhouse-api", "", false, []string{"deleted " + k2 + "-empty", "deleted " + strings.ToLower(k1) + "-soil"}))
	if branches() != before-1 {
		t.Fatalf("branches %d -> %d", before, branches())
	}

	// a second clone of the same repository reads as one
	_, clone := gitConnect(t, e, "infra")
	gitPost(t, e.srv.URL, clone, gitMsg("greenhouse-api", strings.ToLower(k1)+"-soil", true, nil, [2]string{shaA, "Threshold"}))
	raw = e.admin.want(t, "GET", "/api/v1/issues/"+k1, nil, 200)
	store.Must(t, json.Unmarshal(raw, &card))
	if len(card.Git) != 1 || card.Git[0].Branches[0].Total != 1 {
		t.Fatalf("clones: %s", raw)
	}

	// neither another project's administrator nor a removed repository
	if code, out := withToken(t, e.srv, e.actors[0].token, "GET", "/api/v1/projects/zebra/git/repos", nil); code != 404 {
		t.Fatalf("foreign settings: %d %s", code, out)
	}
	e.admin.want(t, "DELETE", fmt.Sprintf("/api/v1/projects/zebra/git/repos/%d", repoID), nil, 404)
	e.admin.want(t, "DELETE", fmt.Sprintf("/api/v1/projects/infra/git/repos/%d", repoID), nil, 200)
	if code, _ := gitPost(t, e.srv.URL, token, message); code != 401 {
		t.Fatalf("revoked: %d", code)
	}
	script := string(e.admin.want(t, "GET", "/api/v1/projects/infra/git/script", nil, 200))
	if !strings.Contains(script, "url='http://127.0.0.1:") || strings.Contains(script, "__DOSKA_URL__") {
		t.Fatal("the script has no address")
	}
}

func TestGitLimits(t *testing.T) {
	e := newOneProject(t)
	id := e.card(t, "infra", "one")
	var key string
	store.Must(t, e.st.DB.QueryRow(fmt.Sprintf(`SELECT p.prefix || '-' || t.seq FROM tasks t JOIN projects p ON p.key = t.project WHERE t.id = %d`, id)).Scan(&key))

	req, err := http.NewRequest("POST", e.srv.URL+"/api/v1/projects/infra/git/repos", strings.NewReader("{}"))
	store.Must(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(e.admin.cookie)
	res, err := http.DefaultClient.Do(req)
	store.Must(t, err)
	res.Body.Close()
	if res.StatusCode != 201 || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("token answer: %d %q", res.StatusCode, res.Header.Get("Cache-Control"))
	}
	repoID, token := gitConnect(t, e, "infra")

	// the card says what it leaves out
	var commits [][2]string
	for i := range 25 {
		commits = append(commits, [2]string{fmt.Sprintf("%040x", i+1), fmt.Sprintf("step %d", i)})
	}
	if code, out := gitPost(t, e.srv.URL, token, gitMsg("api", key+"-x", true, nil, commits...)); code != 204 {
		t.Fatalf("report: %d %s", code, out)
	}
	if page := string(e.admin.want(t, "GET", "/browse/"+key, nil, 200)); !strings.Contains(page, "Last 20 of 25") {
		t.Fatal("the list is cut without a word")
	}

	// an archived project: nothing is written, nothing is removed
	state := func() string {
		var last, committed string
		store.Must(t, e.st.DB.QueryRow(`SELECT last_at, committed_at FROM git_repos WHERE last_at IS NOT NULL`).Scan(&last, &committed))
		return fmt.Sprint(last, committed, e.count(t, `SELECT COUNT(*) FROM git_commits`), e.count(t, `SELECT COUNT(*) FROM git_repos`))
	}
	before := state()
	e.admin.want(t, "POST", "/api/v1/projects/infra/archive", map[string]any{"confirm": true}, 200)
	time.Sleep(10 * time.Millisecond)
	if code, out := gitPost(t, e.srv.URL, token, gitMsg("api", key+"-y", true, nil, [2]string{shaA, "late"})); code != 204 {
		t.Fatalf("report to an archived project: %d %s", code, out)
	}
	if code, out := e.admin.do(t, "DELETE", fmt.Sprintf("/api/v1/projects/infra/git/repos/%d", repoID), nil); code < 400 {
		t.Fatalf("removal in an archived project: %d %s", code, out)
	}
	if after := state(); after != before {
		t.Fatalf("an archived project changed: %s -> %s", before, after)
	}

	// accepted reports run out too, for one repository only
	_, other := gitConnect(t, e, "zebra")
	limited := false
	for i := 0; i < gitBurst+200 && !limited; i++ {
		code, _ := gitPost(t, e.srv.URL, token, gitMsg("api", "main", true, nil))
		limited = code == 429
		if !limited && code != 204 {
			t.Fatalf("report %d: %d", i, code)
		}
		if i < gitBurst/2 && limited {
			t.Fatalf("limited after %d reports", i)
		}
	}
	if !limited {
		t.Fatal("accepted reports are not limited")
	}
	if code, _ := gitPost(t, e.srv.URL, other, gitMsg("web", "main", true, nil)); code != 204 {
		t.Fatalf("another repository is held back: %d", code)
	}
}

func TestGitQuietDays(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	for ago, want := range map[time.Duration]int{6 * 24 * time.Hour: 0, issue.GitQuietAfter: 7, 30 * 24 * time.Hour: 30} {
		if got := issue.GitQuietDays(now.Add(-ago).Format(issue.TimeLayout), now); got != want {
			t.Errorf("%v: %d, want %d", ago, got, want)
		}
	}
}

func TestGitPublicURL(t *testing.T) {
	for v, want := range map[string]string{"": "", "https://doska.example.com/": "https://doska.example.com", "http://127.0.0.1:8095": "http://127.0.0.1:8095"} {
		if got, err := PublicURL(v); err != nil || got != want {
			t.Errorf("%q: %q %v", v, got, err)
		}
	}
	for _, v := range []string{"doska.example.com", "ftp://x", "https://a'b", "https://u:p@host", "https://host/?q=1", "https://host/$(id)"} {
		if got, err := PublicURL(v); err == nil {
			t.Errorf("%q accepted as %q", v, got)
		}
	}
}
