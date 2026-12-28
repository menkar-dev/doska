package web

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

func checkLinks(t *testing.T, st *store.Store, path string) {
	t.Helper()
	var bad, linked int
	err := st.DB.QueryRow(`SELECT COUNT(*) FROM tasks t WHERE COALESCE(t.assignee_id, 0) <>
		COALESCE((SELECT u.id FROM users u WHERE u.author = t.assignee), 0)`).Scan(&bad)
	if err == nil {
		err = st.DB.QueryRow(`SELECT COUNT(*) FROM tasks WHERE assignee_id IS NOT NULL`).Scan(&linked)
	}
	if err != nil || bad != 0 || linked == 0 {
		t.Fatalf("%s: text and link differ on %d issues, linked %d, %v", path, bad, linked, err)
	}
}

func TestEveryAssigneeWriteKeepsTheLink(t *testing.T) {
	srv, st := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	newUser(t, admin, "mia")
	newUser(t, admin, "leo")
	bot, _ := agentWithRole(t, srv, admin, "bot-docs", "developer")

	var made struct{ ID int64 }
	json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "a", "project": "infra", "assignee": "mia"}, 201), &made)
	checkLinks(t, st, "REST create")
	at := fmt.Sprintf("/api/v1/issues/%d", made.ID)
	for name, body := range map[string]map[string]any{
		"REST patch":   {"assignee": "leo"},
		"REST outside": {"assignee": "somebody-else"},
		"REST back":    {"assignee": "mia"},
		"REST clear":   {"assignee": ""},
		"REST undo":    {"assignee": "leo"},
	} {
		admin.want(t, "PATCH", at, body, 200)
		checkLinks2(t, st, name, made.ID)
	}
	admin.want(t, "PATCH", at, map[string]any{"assignee": "mia"}, 200)
	admin.want(t, "POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{made.ID}, "assignee": "leo"}, 200)
	checkLinks(t, st, "bulk")
	admin.want(t, "POST", "/api/v1/command", map[string]any{"ids": []int64{made.ID}, "command": "for mia"}, 200)
	checkLinks(t, st, "command")
	if ok, out := mcpTool(t, srv, bot, "update_task", map[string]any{"id": made.ID, "assignee": "me"}); !ok {
		t.Fatal(out)
	}
	checkLinks(t, st, "MCP update")
	if got := assigneeOf(t, st, made.ID); got != "bot-docs" {
		t.Fatalf("me over a personal token: %q", got)
	}
	if ok, out := mcpTool(t, srv, bot, "create_task", map[string]any{"title": "b", "project": "infra", "assignee": "me"}); !ok {
		t.Fatal(out)
	}
	checkLinks(t, st, "MCP create")

	data := []byte("Summary,Assignee\nImported,Mia M\n")
	opt := importOptions("imp")
	opt["people"] = map[string]any{"Mia M": "mia"}
	call := importCall{path: "/api/v1/imports/preview", data: data, options: opt, cookie: admin.cookie}
	var p struct{ Fingerprint string }
	if code, out := call.do(t, srv); code != 200 {
		t.Fatalf("preview: %d %s", code, out)
	} else {
		json.Unmarshal(out, &p)
	}
	call.path, opt["fingerprint"] = "/api/v1/imports", p.Fingerprint
	if code, out := call.do(t, srv); code >= 300 {
		t.Fatalf("import: %d %s", code, out)
	}
	checkLinks(t, st, "import")
	var imported int
	st.DB.QueryRow(`SELECT COUNT(*) FROM tasks t JOIN users u ON u.id = t.assignee_id WHERE t.project = 'imp' AND u.author = 'mia'`).Scan(&imported)
	if imported != 1 {
		t.Fatalf("imported issue has no link: %d", imported)
	}
}

func checkLinks2(t *testing.T, st *store.Store, path string, id int64) {
	t.Helper()
	var bad int
	err := st.DB.QueryRow(`SELECT COUNT(*) FROM tasks t WHERE t.id = ? AND COALESCE(t.assignee_id, 0) <>
		COALESCE((SELECT u.id FROM users u WHERE u.author = t.assignee), 0)`, id).Scan(&bad)
	if err != nil || bad != 0 {
		t.Fatalf("%s: text and link differ, %v", path, err)
	}
}

func assigneeOf(t *testing.T, st *store.Store, id int64) (who string) {
	t.Helper()
	if err := st.DB.QueryRow(`SELECT assignee FROM tasks WHERE id = ?`, id).Scan(&who); err != nil {
		t.Fatal(err)
	}
	return who
}

func TestDemoBoardIsLinked(t *testing.T) {
	srv, st := usersServer(t)
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	admin.want(t, "POST", "/api/v1/demo", nil, 201)
	checkLinks(t, st, "demo")
}

func titles(t *testing.T, raw []byte) []string {
	t.Helper()
	var page struct{ Items []struct{ Title string } }
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	out := []string{}
	for _, x := range page.Items {
		out = append(out, x.Title)
	}
	slices.Sort(out)
	return out
}

func tokenTitles(t *testing.T, srv *httptest.Server, token, path string) []string {
	t.Helper()
	code, out := withToken(t, srv, token, "GET", path, nil)
	if code != 200 {
		t.Fatalf("%s: %d %s", path, code, out)
	}
	return titles(t, out)
}

func TestCurrentUserIsTheViewer(t *testing.T) {
	srv, st := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	mk := func(title, who string) {
		admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": title, "project": "infra", "assignee": who}, 201)
	}
	mk("stale", "zoe") // no such user yet
	mia, miaSess := newUser(t, admin, "mia")
	leo, leoSess := newUser(t, admin, "leo")
	zoe, zoeSess := newUser(t, admin, "zoe")
	for _, u := range []int64{mia.ID, leo.ID, zoe.ID} {
		setRole(t, admin, "infra", u, "developer")
	}
	bot, _ := agentWithRole(t, srv, admin, "bot-docs", "developer")
	mk("mine-mia", "mia")
	mk("mine-leo", "leo")
	mk("mine-bot", "bot-docs")
	mk("mine-owner", "owner")

	const jql = "/api/v1/search?jql=assignee%20%3D%20currentUser%28%29"
	check := func(who string, got []string, want ...string) {
		t.Helper()
		if want == nil {
			want = []string{}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", who, got, want)
		}
	}
	check("mia", titles(t, miaSess.want(t, "GET", jql, nil, 200)), "mine-mia")
	check("leo", titles(t, leoSess.want(t, "GET", jql, nil, 200)), "mine-leo")
	check("bot", tokenTitles(t, srv, bot, jql), "mine-bot")
	check("owner", titles(t, admin.want(t, "GET", jql, nil, 200)), "mine-owner")
	check("shared token", tokenTitles(t, srv, usersToken, jql), "mine-owner")
	check("zoe", titles(t, zoeSess.want(t, "GET", jql, nil, 200)))
	check("zoe mine", titles(t, zoeSess.want(t, "GET", "/api/v1/issues?assignee=mine", nil, 200)))
	check("bot mine", tokenTitles(t, srv, bot, "/api/v1/issues?assignee=mine"), "mine-bot")
	check("mia me", titles(t, miaSess.want(t, "GET", "/api/v1/issues?assignee=me", nil, 200)), "mine-mia")
	check("mia literal", titles(t, miaSess.want(t, "GET", "/api/v1/search?jql=assignee%20%3D%20me", nil, 200)), "mine-mia")
	check("leo not mine", titles(t, leoSess.want(t, "GET", "/api/v1/search?jql=assignee%20%21%3D%20currentUser%28%29", nil, 200)),
		"mine-bot", "mine-mia", "mine-owner", "seed bot-docs", "stale")

	admin.want(t, "PATCH", "/api/v1/issues/1", map[string]any{"title": "stale"}, 200)
	admin.want(t, "PATCH", "/api/v1/issues/1", map[string]any{"priority": "P0"}, 200)
	var linked int
	st.DB.QueryRow(`SELECT COUNT(*) FROM tasks WHERE title = 'stale' AND assignee_id IS NOT NULL`).Scan(&linked)
	if linked != 0 {
		t.Error("a later user inherited an issue")
	}

	var f struct{ ID int64 }
	json.Unmarshal(miaSess.want(t, "POST", "/api/v1/filters", map[string]any{"name": "my open", "jql": "assignee = currentUser()"}, 201), &f)
	count := func(who string, raw []byte, want int) {
		t.Helper()
		var list struct{ Counts map[string]int }
		if err := json.Unmarshal(raw, &list); err != nil || list.Counts[fmt.Sprint(f.ID)] != want {
			t.Errorf("%s: %v %s, want count %d", who, err, raw, want)
		}
	}
	count("mia", miaSess.want(t, "GET", "/api/v1/filters?counts=true", nil, 200), 1)
	count("zoe", zoeSess.want(t, "GET", "/api/v1/filters?counts=true", nil, 200), 0)
}
