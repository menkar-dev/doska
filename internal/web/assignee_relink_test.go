package web

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

func linked(t *testing.T, st *store.Store, id int64) bool {
	t.Helper()
	var n int
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM tasks WHERE id = ? AND assignee_id IS NOT NULL`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

func TestNamingTheAssigneeAgainLinksIt(t *testing.T) {
	srv, st, admin, grant := rightsBoard(t)
	bot, _ := agentWithRole(t, srv, admin, "bot-docs", "developer")
	mk := func() int64 {
		var made struct{ ID int64 }
		json.Unmarshal(admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "a", "project": "infra", "assignee": "zoe"}, 201), &made)
		return made.ID
	}
	a, b := mk(), mk()
	zoe, zoeSess := newUser(t, admin, "zoe")
	setRole(t, admin, "infra", zoe.ID, "crew")
	grant("edit", "take")
	at := fmt.Sprintf("/api/v1/issues/%d", a)

	admin.want(t, "PATCH", at, map[string]any{"title": "renamed"}, 200)
	zoeSess.want(t, "PATCH", at, map[string]any{"assignee": "zoe"}, 200)
	if linked(t, st, a) {
		t.Fatal("linked without the assignee being named under assign")
	}
	ok, out := mcpTool(t, srv, bot, "update_task", map[string]any{"id": a, "assignee": "zoe"})
	if !ok || !linked(t, st, a) || !strings.Contains(strings.Join(strings.Fields(out), ""), `"changed":["assignee"]`) {
		t.Fatalf("named again: %v linked %v %s", ok, linked(t, st, a), out)
	}
	ok, out = mcpTool(t, srv, bot, "update_task", map[string]any{"id": a, "assignee": "zoe"})
	if !ok || !strings.Contains(strings.Join(strings.Fields(out), ""), `"ignored":["assignee"]`) {
		t.Fatalf("already linked: %v %s", ok, out)
	}
	admin.want(t, "POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{b}, "assignee": "zoe"}, 200)
	if !linked(t, st, b) {
		t.Fatal("bulk did not link")
	}
}

func TestDashboardOfAPersonalToken(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	bot, _ := agentWithRole(t, srv, admin, "bot-docs", "developer")
	admin.want(t, "POST", "/api/v1/issues", map[string]any{"title": "for the bot", "project": "infra", "assignee": "bot-docs"}, 201)
	ok, out := mcpTool(t, srv, bot, "get_dashboard", map[string]any{})
	if !ok || !strings.Contains(out, "for the bot") {
		t.Errorf("get_dashboard: %v %s", ok, out)
	}
	if code, raw := withToken(t, srv, bot, "GET", "/api/v1/dashboard", nil); code != 200 || !strings.Contains(string(raw), "for the bot") {
		t.Errorf("REST dashboard: %d %s", code, raw)
	}
}

func TestImportMapsMeToTheImporter(t *testing.T) {
	srv, st := usersServer(t)
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	admin.want(t, "POST", "/api/v1/users", map[string]any{"username": "mia", "password": "mia-password-1", "role": "admin"}, 201)
	mia := mustLogin(t, srv, "mia", "mia-password-1")
	opt := importOptions("imp")
	opt["people"] = map[string]any{"Mia M": "me"}
	call := importCall{path: "/api/v1/imports/preview", data: []byte("Summary,Assignee\nImported,Mia M\n"), options: opt, cookie: mia.cookie}
	var p struct{ Fingerprint string }
	code, out := call.do(t, srv)
	if code != 200 {
		t.Fatalf("preview: %d %s", code, out)
	}
	json.Unmarshal(out, &p)
	call.path, opt["fingerprint"] = "/api/v1/imports", p.Fingerprint
	if code, out := call.do(t, srv); code >= 300 {
		t.Fatalf("import: %d %s", code, out)
	}
	var who string
	if err := st.DB.QueryRow(`SELECT assignee FROM tasks WHERE project = 'imp'`).Scan(&who); err != nil || who != "mia" {
		t.Errorf("assignee %q, %v", who, err)
	}
}

func TestLaunchAndClaimLinkTheAgent(t *testing.T) {
	e := newRunsEnv(t, 2)
	task, _ := e.launched(t, "bot-dev-1")
	if got := assigneeOf(t, e.st, task); got != "bot-dev-1" || !linked(t, e.st, task) {
		t.Errorf("launch: %q", got)
	}
	byRole := e.task(t)
	var d struct{ ID int64 }
	json.Unmarshal(e.admin.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/launch", byRole), map[string]any{"role": "dev"}, 201), &d)
	e.must(t, d.ID, "claim", map[string]any{"claim": claimA})
	if got := assigneeOf(t, e.st, byRole); !strings.HasPrefix(got, "bot-dev-") || !linked(t, e.st, byRole) {
		t.Errorf("claim: %q", got)
	}
}
