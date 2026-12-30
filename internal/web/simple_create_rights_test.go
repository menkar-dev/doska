package web

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// Creating a card past the first column of a simple project is a move there.
func TestSimpleCreateAsksForTheRightToMove(t *testing.T) {
	srv, st, admin, _ := rightsBoard(t)
	base := seededGrants(t, admin)
	var schemes struct{ Items []struct{ ID int64 } }
	json.Unmarshal(admin.want(t, "GET", "/api/v1/permission-schemes", nil, 200), &schemes)
	grant := func(author bool) {
		t.Helper()
		grants := map[string][]string{}
		for p, roles := range base {
			grants[p] = append([]string{}, roles...)
		}
		grants["browse"] = append(grants["browse"], "crew")
		grants["create"] = append(grants["create"], "crew")
		grants["transition"] = slices.DeleteFunc(grants["transition"], func(r string) bool { return !author && r == "@author" })
		admin.want(t, "PATCH", fmt.Sprintf("/api/v1/permission-schemes/%d", schemes.Items[0].ID), map[string]any{"grants": grants}, 200)
	}
	grant(false)
	tok, id := agentWithRole(t, srv, admin, "bot-crew", "crew")
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "fair", "mode": "simple"}, 201)
	setRole(t, admin, "fair", id, "crew")
	human, err := st.CreateUser(context.Background(), store.UserInput{Username: "carol", Password: "carol-password-1"})
	store.Must(t, err)
	setRole(t, admin, "fair", human.ID, "crew")
	carol := mustLogin(t, srv, "carol", "carol-password-1")

	try := func(status string, want bool) {
		t.Helper()
		body := map[string]any{"title": "a", "project": "fair"}
		if status != "" {
			body["status"] = status
		}
		code, out := withToken(t, srv, tok, "POST", "/api/v1/issues", body)
		if ok := code == 201; ok != want || !want && code != 403 {
			t.Errorf("REST %q: %d %s", status, code, out)
		}
		if done, text := mcpTool(t, srv, tok, "create_task", body); done != want {
			t.Errorf("MCP %q: %v %s", status, done, text)
		}
	}
	offered := func(want bool) {
		t.Helper()
		page := string(carol.want(t, "GET", "/?project=fair", nil, 200))
		if !strings.Contains(page, `data-col="in_progress"`) {
			t.Fatalf("no board: %.200s", page)
		}
		_, rest, _ := strings.Cut(page, `data-col="in_progress"`)
		rest, _, _ = strings.Cut(rest, `data-col="`)
		if got := strings.Contains(rest, "data-add-here"); got != want {
			t.Errorf("add button in the second column: %v", got)
		}
		m := regexp.MustCompile(`data-states="([^"]*)"`).FindStringSubmatch(page)
		var states map[string]map[string][]createState
		if m == nil || json.Unmarshal([]byte(html.UnescapeString(m[1])), &states) != nil {
			t.Fatal("no states of the create form")
		}
		list := states["fair"]["backlog"]
		if got := len(list) > 1; got != want {
			t.Errorf("states of the create form: %v", list)
		}
		for _, x := range list[1:] {
			if !x.Initial {
				t.Errorf("state %s is not taken by the create call", x.Key)
			}
		}
	}
	count := func() int {
		var p struct{ Total int }
		json.Unmarshal(admin.want(t, "GET", "/api/v1/issues?project=fair", nil, 200), &p)
		return p.Total
	}
	try("", true)
	try("todo", true)
	n := count()
	try("in_progress", false)
	try("done", false)
	if count() != n {
		t.Errorf("a refused create left a card")
	}
	offered(false)

	grant(true)
	try("in_progress", true)
	try("done", true)
	offered(true)
}

func TestParkedCardsFollowARenamedStatus(t *testing.T) {
	_, _, admin := simpleBoard(t)
	var own struct{ ID int64 }
	json.Unmarshal(admin.want(t, "POST", "/api/v1/workflows", map[string]any{"name": "Short", "statuses": []map[string]any{
		{"key": "todo", "label": "Backlog", "category": "backlog", "color": "#868e96"},
		{"key": "working", "label": "Working", "category": "active", "color": "#3b5bdb"},
		{"key": "done", "label": "Done", "category": "done", "color": "#2b8a3e"},
		{"key": "dropped", "label": "Dropped", "category": "cancelled", "color": "#adb5bd"},
	}}, 201), &own)
	wid := own.ID
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "shop", "workflow_id": wid}, 201)
	id, path := made(t, admin, map[string]any{"project": "shop"})
	const mode = "/api/v1/projects/shop/mode"
	admin.want(t, "PUT", mode, map[string]any{"mode": "simple"}, 200)
	admin.want(t, "POST", "/api/v1/projects/shop/columns", map[string]any{"label": "Ask"}, 201)
	admin.want(t, "PATCH", path, map[string]any{"status": "ask"}, 200)
	admin.want(t, "PUT", mode, map[string]any{"mode": "full"}, 200)
	at := issueStatus(t, admin, id)

	wpath := fmt.Sprintf("/api/v1/workflows/%d", wid)
	var wf struct {
		Name        string           `json:"name"`
		Statuses    []map[string]any `json:"statuses"`
		Transitions []map[string]any `json:"transitions"`
	}
	json.Unmarshal(admin.want(t, "GET", wpath, nil, 200), &wf)
	for _, s := range wf.Statuses {
		if s["key"] == at {
			s["key"] = "renamed"
		}
	}
	for _, tr := range wf.Transitions {
		for _, end := range []string{"from", "to"} {
			if tr[end] == at {
				tr[end] = "renamed"
			}
		}
	}
	admin.want(t, "PUT", wpath, map[string]any{"name": wf.Name, "statuses": wf.Statuses, "transitions": wf.Transitions}, 200)

	admin.want(t, "PUT", mode, map[string]any{"mode": "simple"}, 200)
	cols := columnsOf(t, admin, "shop")
	if s := issueStatus(t, admin, id); s != "ask" || slices.Contains(cols, "renamed") {
		t.Fatalf("card %q (left as %q), columns %v", s, at, cols)
	}
}
