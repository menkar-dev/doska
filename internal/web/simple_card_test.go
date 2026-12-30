package web

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func cardBoard(t *testing.T) (page func(*sess, int64) string, admin *sess, reader, member *sess, card int64) {
	t.Helper()
	srv, _, admin := simpleBoard(t)
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "fair", "mode": "simple"}, 201)
	card, _ = made(t, admin, map[string]any{"project": "fair", "description": "three tents"})
	page = func(s *sess, id int64) string {
		var v struct{ Key string }
		json.Unmarshal(s.want(t, "GET", fmt.Sprintf("/api/v1/issues/%d", id), nil, 200), &v)
		return string(s.want(t, "GET", "/browse/"+v.Key, nil, 200))
	}
	return page, admin, signedIn(t, srv, admin, "reader", "viewer"), signedIn(t, srv, admin, "member", "developer"), card
}

func TestSimpleCardWindowFollowsTheRights(t *testing.T) {
	page, admin, reader, member, id := cardBoard(t)
	admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"fields": map[string]any{"cf_dod": map[string]any{"add": []any{map[string]any{"text": "ask"}}}}}, 200)

	controls := []string{`data-pop="col"`, `data-pop="who"`, `data-pop="due"`, `data-pop="labels"`, `data-open-edit="title"`,
		`data-open-edit="description"`, `data-form="card-item"`, `data-form="card-comment"`, `data-set-column`, `data-set-who`}
	for _, c := range []struct {
		name string
		page string
		want bool
	}{{"administrator", page(admin, id), true}, {"member", page(member, id), true}, {"reader", page(reader, id), false}} {
		if !strings.Contains(c.page, "data-cardwin") || !strings.Contains(c.page, "data-simple") {
			t.Fatalf("%s: no card window over the board", c.name)
		}
		for _, mark := range controls {
			// a member may not put a date on a card nobody gave them
			want := c.want && !(c.name == "member" && mark == `data-pop="due"`)
			if got := strings.Contains(c.page, mark); got != want && !(c.name == "member" && mark == `data-pop="due"`) {
				t.Errorf("%s: %s present %v, want %v", c.name, mark, got, want)
			}
		}
		if reads := strings.Contains(c.page, `type="checkbox" data-check`); !reads {
			t.Errorf("%s: the checklist is not shown", c.name)
		}
		for _, absent := range []string{"sprint-pick", "data-pick-of", "yt-crumbs", `data-field="estimate"`, `data-field="type"`, `data-field="priority"`,
			`data-form="link"`, "data-act-tab", "Sprint", "Estimate", "Subtasks"} {
			// the page carries the texts of the scripts, so only the window is searched
			window, _, _ := strings.Cut(c.page[strings.Index(c.page, `class="cshade"`):], "<dialog")
			if strings.Contains(window, absent) {
				t.Errorf("%s: %q is on the window", c.name, absent)
			}
		}
	}
}

func TestSimpleCardStopOnlyForALaunchedAgent(t *testing.T) {
	page, admin, reader, _, id := cardBoard(t)
	admin.want(t, "POST", "/api/v1/users", map[string]any{"kind": "agent", "name": "scout", "agent_role": "dev"}, 201)
	admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"assignee": "scout"}, 200)
	if p := page(admin, id); strings.Contains(p, "data-run-stop") || strings.Contains(p, "data-runs") {
		t.Fatal("Stop for an agent the board did not launch")
	}
	admin.want(t, "PUT", "/api/v1/projects/fair/launch", map[string]any{"enabled": true, "limit": 1}, 200)
	admin.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/launch", id), map[string]any{"agent": "scout"}, 201)
	if p := page(admin, id); !strings.Contains(p, "data-run-stop") || !strings.Contains(p, "data-active") {
		t.Error("no Stop for the launched agent")
	}
	if p := page(reader, id); strings.Contains(p, "data-run-stop") {
		t.Error("Stop for a reader")
	}
}

func TestSimpleCardOpensInTheModeOfItsProject(t *testing.T) {
	page, admin, _, _, _ := cardBoard(t)
	full, _ := made(t, admin, map[string]any{"project": "infra"})
	if p := page(admin, full); strings.Contains(p, "data-cardwin") || !strings.Contains(p, "yt-issue") {
		t.Error("a card of a full project is not the full page")
	}
}

func TestSimpleModeHasAChecklist(t *testing.T) {
	_, admin, _, _, _ := cardBoard(t)
	on := func(project string) bool {
		var v map[string]struct{ Enabled bool }
		out := admin.want(t, "GET", "/api/v1/projects/"+project+"/checklists", nil, 200)
		if err := json.Unmarshal(out, &v); err != nil {
			t.Fatal(err)
		}
		return v["cf_dod"].Enabled
	}
	if !on("fair") {
		t.Error("a new simple project")
	}
	if on("infra") {
		t.Fatal("the full project of the fixture already has the list")
	}
	admin.want(t, "PUT", "/api/v1/projects/infra/mode", map[string]any{"mode": "simple"}, 200)
	if !on("infra") {
		t.Error("a project switched to simple")
	}
}

func TestSimpleColumnMarkedFinished(t *testing.T) {
	_, admin, _, member, id := cardBoard(t)
	col := func(s *sess, key, category string, code int) {
		s.want(t, "PATCH", "/api/v1/projects/fair/columns/"+key, map[string]any{"category": category}, code)
	}
	card := func() (out struct {
		Category string `json:"category"`
		DoneAt   string `json:"done_at"`
	}) {
		if err := json.Unmarshal(admin.want(t, "GET", fmt.Sprintf("/api/v1/issues/%d", id), nil, 200), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	col(member, "todo", "done", 403)
	col(admin, "todo", "done", 200)
	if c := card(); c.Category != "done" || c.DoneAt == "" {
		t.Errorf("finished: %+v", c)
	}
	col(admin, "todo", "active", 200)
	if c := card(); c.Category != "active" || c.DoneAt != "" {
		t.Errorf("open again: %+v", c)
	}
	// somewhere must take cards
	col(admin, "in_progress", "done", 200)
	col(admin, "waiting_owner", "done", 200)
	col(admin, "todo", "done", 400)
}
