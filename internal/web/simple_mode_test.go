package web

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

func columnsOf(t *testing.T, admin *sess, project string) []string {
	t.Helper()
	var w struct{ Statuses []struct{ Key string } }
	json.Unmarshal(admin.want(t, "GET", "/api/v1/projects/"+project+"/workflow", nil, 200), &w)
	var keys []string
	for _, s := range w.Statuses {
		keys = append(keys, s.Key)
	}
	return keys
}

func issueStatus(t *testing.T, admin *sess, id int64) string {
	t.Helper()
	var x struct{ Status string }
	json.Unmarshal(admin.want(t, "GET", fmt.Sprintf("/api/v1/issues/%d", id), nil, 200), &x)
	return x.Status
}

func projectMode(t *testing.T, out []byte) (mode string, wid int64) {
	t.Helper()
	var p struct {
		Mode       string
		WorkflowID int64 `json:"workflow_id"`
	}
	json.Unmarshal(out, &p)
	return p.Mode, p.WorkflowID
}

func simpleBoard(t *testing.T) (*httptest.Server, *store.Store, *sess) {
	t.Helper()
	srv, st, admin, _ := rightsBoard(t)
	return srv, st, admin
}

const templateColumns = "todo,in_progress,waiting_owner,done,cancelled"

func TestSimpleProjectStartsWithItsOwnColumns(t *testing.T) {
	_, _, admin := simpleBoard(t)
	// a shared workflow with the owner's name for it must not get in the way
	admin.want(t, "POST", "/api/v1/workflows", map[string]any{"name": "Simple", "copy_from": 1}, 201)

	mode, _ := projectMode(t, admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "plain"}, 201))
	if mode != "full" {
		t.Fatalf("without the field: %q", mode)
	}
	mode, wid := projectMode(t, admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "fair", "mode": "simple"}, 201))
	if got := strings.Join(columnsOf(t, admin, "fair"), ","); mode != "simple" || got != templateColumns {
		t.Fatalf("mode %q, columns %s", mode, got)
	}
	var list struct{ Items []struct{ ID int64 } }
	json.Unmarshal(admin.want(t, "GET", "/api/v1/workflows?limit=200", nil, 200), &list)
	for _, w := range list.Items {
		if w.ID == wid {
			t.Fatal("private columns are offered as a workflow")
		}
	}
	admin.want(t, "POST", "/api/v1/projects/plain/workflow", map[string]any{"workflow_id": wid}, 400)
	admin.want(t, "POST", "/api/v1/projects/fair/workflow", map[string]any{"workflow_id": 1}, 400)
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "thief", "workflow_id": wid}, 400)
	admin.want(t, "PUT", fmt.Sprintf("/api/v1/workflows/%d", wid), map[string]any{"name": "x",
		"statuses": []any{map[string]any{"key": "todo", "label": "x", "category": "backlog"}}}, 400)
	admin.want(t, "DELETE", fmt.Sprintf("/api/v1/workflows/%d", wid), nil, 400)
	admin.want(t, "PATCH", "/api/v1/projects/fair", map[string]any{"mode": "full"}, 400)

	// free movement, and a card in any column
	id, path := made(t, admin, map[string]any{"project": "fair"})
	if s := issueStatus(t, admin, id); s != "todo" {
		t.Fatalf("lands in %q", s)
	}
	admin.want(t, "PATCH", path, map[string]any{"status": "done"}, 200)
	admin.want(t, "PATCH", path, map[string]any{"status": "todo"}, 200)
	made(t, admin, map[string]any{"project": "fair", "status": "in_progress"})

	page := string(admin.want(t, "GET", "/?project=fair", nil, 200))
	for _, col := range strings.Split(templateColumns, ",") {
		if !strings.Contains(page, `data-col="`+col+`"`) {
			t.Errorf("no column %s on the board", col)
		}
	}
	admin.want(t, "DELETE", "/api/v1/projects/fair?delete_tasks=2", nil, 200)
}

func TestSimpleModeRights(t *testing.T) {
	srv, _, admin := simpleBoard(t)
	lead, leadID := agentWithRole(t, srv, admin, "bot-lead", "developer")
	member, _ := agentWithRole(t, srv, admin, "bot-member", "developer")
	outsider, outID := agentWithRole(t, srv, admin, "bot-outsider", "developer")
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "fair", "mode": "simple"}, 201)
	setRole(t, admin, "fair", leadID, "administrator")
	setRole(t, admin, "fair", outID, "")

	const columns = "/api/v1/projects/fair/columns"
	calls := []struct {
		method, path string
		body         any
		ok           int
	}{
		{"POST", columns, map[string]any{"label": "Ask the school"}, 201},
		{"PATCH", columns + "/ask_the_school", map[string]any{"label": "Ask", "position": 0}, 200},
		{"DELETE", columns + "/ask_the_school", nil, 200},
		{"PUT", "/api/v1/projects/fair/mode", map[string]any{"mode": "full", "dry_run": true}, 200},
	}
	for _, c := range calls {
		if code, out := withToken(t, srv, member, c.method, c.path, c.body); code != 403 {
			t.Errorf("member %s %s: %d %s", c.method, c.path, code, out)
		}
		if code, out := withToken(t, srv, outsider, c.method, c.path, c.body); code != 404 {
			t.Errorf("outsider %s %s: %d %s", c.method, c.path, code, out)
		}
		if code, out := withToken(t, srv, lead, c.method, c.path, c.body); code != c.ok {
			t.Errorf("project administrator %s %s: %d %s", c.method, c.path, code, out)
		}
	}
	// its columns are not for outsiders to read either
	for _, path := range []string{"/api/v1/statuses?limit=200", "/api/v1/meta"} {
		admin.want(t, "POST", columns, map[string]any{"label": "Zqsecret " + fmt.Sprint(len(path))}, 201)
		_, out := withToken(t, srv, outsider, "GET", path, nil)
		if strings.Contains(string(out), "Zqsecret") {
			t.Errorf("%s shows the columns of a hidden project", path)
		}
	}
	// nor once the project works by the full mode and the columns only wait
	admin.want(t, "PUT", "/api/v1/projects/fair/mode", map[string]any{"mode": "full"}, 200)
	for _, path := range []string{"/api/v1/statuses?limit=200", "/api/v1/meta", "/api/v1/workflows?limit=200",
		"/api/v1/jql/suggest?q=status+%3D+"} {
		_, out := withToken(t, srv, outsider, "GET", path, nil)
		if strings.Contains(string(out), "Zqsecret") || strings.Contains(string(out), "zqsecret") {
			t.Errorf("%s shows the columns of a hidden project: %s", path, out)
		}
	}
}

func TestSimpleColumnEditing(t *testing.T) {
	_, _, admin := simpleBoard(t)
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "fair", "mode": "simple"}, 201)
	const columns = "/api/v1/projects/fair/columns"

	admin.want(t, "POST", columns, map[string]any{"label": "Ask the school"}, 201)
	if got := strings.Join(columnsOf(t, admin, "fair"), ","); got != "todo,in_progress,waiting_owner,ask_the_school,done,cancelled" {
		t.Fatalf("new column goes before the closed ones: %s", got)
	}
	admin.want(t, "POST", columns, map[string]any{"label": "ask the school"}, 409)
	admin.want(t, "PATCH", columns+"/ask_the_school", map[string]any{"label": "School", "position": 1}, 200)
	if got := columnsOf(t, admin, "fair"); got[1] != "ask_the_school" {
		t.Fatalf("after the move: %v", got)
	}
	id, _ := made(t, admin, map[string]any{"project": "fair", "status": "ask_the_school"})

	admin.want(t, "DELETE", columns+"/ask_the_school", nil, 409)
	admin.want(t, "DELETE", columns+"/ask_the_school?to=nowhere", nil, 404)
	admin.want(t, "DELETE", columns+"/ask_the_school?to=done", nil, 200)
	if s := issueStatus(t, admin, id); s != "done" || slices.Contains(columnsOf(t, admin, "fair"), "ask_the_school") {
		t.Fatalf("card in %q, columns %v", s, columnsOf(t, admin, "fair"))
	}
	admin.want(t, "DELETE", columns+"/todo", nil, 200)
	admin.want(t, "DELETE", columns+"/waiting_owner", nil, 200)
	// the last column that takes cards stays
	admin.want(t, "DELETE", columns+"/in_progress", nil, 400)
	made(t, admin, map[string]any{"project": "fair"})
	admin.want(t, "POST", "/api/v1/projects/infra/columns", map[string]any{"label": "x"}, 400)
}

func TestSwitchToSimpleAndBack(t *testing.T) {
	_, _, admin := simpleBoard(t)
	_, wid := projectMode(t, admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "shop"}, 201))
	full := columnsOf(t, admin, "shop")
	waiting, wpath := made(t, admin, map[string]any{"project": "shop"})
	admin.want(t, "PATCH", wpath, map[string]any{"status": "waiting_owner"}, 200)
	other, _ := made(t, admin, map[string]any{"project": "shop"})

	const mode = "/api/v1/projects/shop/mode"
	var plan struct {
		Moves  []struct{ Count int }
		Counts struct{ Cards, Columns int }
	}
	json.Unmarshal(admin.want(t, "PUT", mode, map[string]any{"mode": "simple", "dry_run": true}, 200), &plan)
	if len(plan.Moves) != 0 || plan.Counts.Cards != 2 || plan.Counts.Columns != len(full) {
		t.Fatalf("plan: %+v", plan)
	}
	if got := columnsOf(t, admin, "shop"); !slices.Equal(got, full) {
		t.Fatalf("a dry run wrote: %v", got)
	}
	admin.want(t, "PUT", mode, map[string]any{"mode": "simple"}, 200)
	if got := columnsOf(t, admin, "shop"); !slices.Equal(got, full) || issueStatus(t, admin, waiting) != "waiting_owner" {
		t.Fatalf("columns %v, card %s", got, issueStatus(t, admin, waiting))
	}

	admin.want(t, "POST", "/api/v1/projects/shop/columns", map[string]any{"label": "Ask"}, 201)
	admin.want(t, "PATCH", wpath, map[string]any{"status": "ask"}, 200)
	admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", other), map[string]any{"status": "done"}, 200)

	json.Unmarshal(admin.want(t, "PUT", mode, map[string]any{"mode": "full", "dry_run": true}, 200), &plan)
	if len(plan.Moves) != 1 || plan.Moves[0].Count != 1 {
		t.Fatalf("plan back: %+v", plan)
	}
	admin.want(t, "PUT", mode, map[string]any{"mode": "full"}, 200)
	_, now := projectMode(t, projectJSON(t, admin, "shop"))
	if got := columnsOf(t, admin, "shop"); now != wid || !slices.Equal(got, full) {
		t.Fatalf("workflow %d (was %d): %v", now, wid, got)
	}
	if s := issueStatus(t, admin, waiting); s == "ask" || !slices.Contains(full, s) {
		t.Fatalf("card of a simple column: %q", s)
	}
	if s := issueStatus(t, admin, other); s != "done" {
		t.Fatalf("done card: %q", s)
	}

	admin.want(t, "PUT", mode, map[string]any{"mode": "simple"}, 200)
	if s := issueStatus(t, admin, waiting); s != "ask" || !slices.Contains(columnsOf(t, admin, "shop"), "ask") {
		t.Fatalf("back to simple: card %q, columns %v", s, columnsOf(t, admin, "shop"))
	}
}

func projectJSON(t *testing.T, admin *sess, key string) []byte {
	t.Helper()
	var page struct{ Items []json.RawMessage }
	json.Unmarshal(admin.want(t, "GET", "/api/v1/projects?limit=200", nil, 200), &page)
	for _, p := range page.Items {
		var x struct{ Key string }
		json.Unmarshal(p, &x)
		if x.Key == key {
			return p
		}
	}
	t.Fatalf("no project %s", key)
	return nil
}

func TestSimpleCardIsFoundInFullMode(t *testing.T) {
	_, _, admin := simpleBoard(t)
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "fair", "mode": "simple"}, 201)
	id, _ := made(t, admin, map[string]any{"project": "fair"})
	inSprint, spath := made(t, admin, map[string]any{"project": "fair", "status": "in_progress"})
	var sp struct{ ID int64 }
	json.Unmarshal(admin.want(t, "POST", "/api/v1/sprints", map[string]any{"name": "Week"}, 201), &sp)
	admin.want(t, "PATCH", spath, map[string]any{"sprint": "Week"}, 200)
	admin.want(t, "POST", fmt.Sprintf("/api/v1/sprints/%d/start", sp.ID), map[string]any{}, 200)

	admin.want(t, "PUT", "/api/v1/projects/fair/mode", map[string]any{"mode": "full"}, 200)
	for jql, want := range map[string]int64{
		"project = fair AND status = todo AND sprint is EMPTY": id,
		"project = fair AND sprint in openSprints()":           inSprint,
	} {
		var found struct{ Items []struct{ ID int64 } }
		json.Unmarshal(admin.want(t, "GET", "/api/v1/search?jql="+url.QueryEscape(jql), nil, 200), &found)
		if len(found.Items) != 1 || found.Items[0].ID != want {
			t.Errorf("%s: %+v", jql, found.Items)
		}
	}
}
