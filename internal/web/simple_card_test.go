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
			if got := strings.Contains(c.page, mark); got != c.want {
				t.Errorf("%s: %s present %v, want %v", c.name, mark, got, c.want)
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

func TestSimpleCardWindowOfAContributor(t *testing.T) {
	srv, _, admin := simpleBoard(t)
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "fair", "mode": "simple"}, 201)
	helper := signedIn(t, srv, admin, "helper", "contributor")
	own, _ := made(t, helper, map[string]any{"project": "fair"})
	other, _ := made(t, admin, map[string]any{"project": "fair"})
	window := func(id int64) string {
		var v struct{ Key string }
		json.Unmarshal(helper.want(t, "GET", fmt.Sprintf("/api/v1/issues/%d", id), nil, 200), &v)
		return string(helper.want(t, "GET", "/browse/"+v.Key, nil, 200))
	}
	mine, theirs := window(own), window(other)
	for _, mark := range []string{`data-open-edit="title"`, `data-open-edit="description"`, `data-pop="col"`, `data-pop="labels"`} {
		if !strings.Contains(mine, mark) || strings.Contains(theirs, mark) {
			t.Errorf("%s: own card %v, another's %v", mark, strings.Contains(mine, mark), strings.Contains(theirs, mark))
		}
	}
	if !strings.Contains(theirs, `data-form="card-comment"`) {
		t.Error("no comment on another's card")
	}
}

func TestSimpleModeKeepsAChecklistSetting(t *testing.T) {
	_, admin, _, _, _ := cardBoard(t)
	plan := func(project string, dry bool) string {
		var v struct{ Checklist string }
		out := admin.want(t, "PUT", "/api/v1/projects/"+project+"/mode", map[string]any{"mode": "simple", "dry_run": dry}, 200)
		if err := json.Unmarshal(out, &v); err != nil {
			t.Fatal(err)
		}
		return v.Checklist
	}
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "plain"}, 201)
	admin.want(t, "PUT", "/api/v1/projects/infra/checklists", map[string]any{"cf_dod": map[string]any{"enabled": false, "mode": "warn"}}, 200)
	if got := plan("plain", true); got != "cf_dod" {
		t.Errorf("the plan of a project with no setting: %q", got)
	}
	if got := plan("infra", true); got != "" {
		t.Errorf("the plan of a project that switched the list off: %q", got)
	}
	plan("infra", false)
	var v map[string]struct {
		Enabled bool
		Mode    string
	}
	if err := json.Unmarshal(admin.want(t, "GET", "/api/v1/projects/infra/checklists", nil, 200), &v); err != nil {
		t.Fatal(err)
	}
	if v["cf_dod"].Enabled || v["cf_dod"].Mode != "warn" {
		t.Errorf("the setting changed: %+v", v["cf_dod"])
	}
}

// A column marked finished, and its cards, come back as they were from the full mode.
func TestSimpleColumnFinishedSurvivesTheFullMode(t *testing.T) {
	_, admin, _, _, id := cardBoard(t)
	open, _ := made(t, admin, map[string]any{"project": "fair"})
	type state struct {
		Status   string `json:"status"`
		Category string `json:"category"`
		DoneAt   string `json:"done_at"`
	}
	card := func(id int64) (out state) {
		if err := json.Unmarshal(admin.want(t, "GET", fmt.Sprintf("/api/v1/issues/%d", id), nil, 200), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	mode := func(to string) {
		admin.want(t, "PUT", "/api/v1/projects/fair/mode", map[string]any{"mode": to}, 200)
	}
	admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"status": "in_progress"}, 200)
	admin.want(t, "PATCH", "/api/v1/projects/fair/columns/in_progress", map[string]any{"category": "done"}, 200)
	was := card(id)
	mode("full")
	if c := card(id); c.Category != "done" || c.DoneAt != was.DoneAt {
		t.Errorf("in the full mode: %+v, was %+v", c, was)
	}
	admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", open), map[string]any{"status": "in_progress"}, 200)
	mode("simple")
	if c := card(id); c != was {
		t.Errorf("back: %+v, was %+v", c, was)
	}
	if c := card(open); c.Category == "done" || c.DoneAt != "" {
		t.Errorf("an open card was finished by the switch: %+v", c)
	}
}

// A column whose cards leave by category may itself receive cards: those stay where they came.
func TestModeSwitchDoesNotChainMoves(t *testing.T) {
	_, admin, _, _, _ := cardBoard(t)
	const columns = "/api/v1/projects/fair/columns"
	admin.want(t, "POST", columns, map[string]any{"label": "Checking"}, 201)
	admin.want(t, "POST", columns, map[string]any{"label": "Ready"}, 201)
	open, path := made(t, admin, map[string]any{"project": "fair"})
	admin.want(t, "PATCH", path, map[string]any{"status": "checking"}, 200)
	finished, path := made(t, admin, map[string]any{"project": "fair"})
	admin.want(t, "PATCH", path, map[string]any{"status": "ready"}, 200)
	admin.want(t, "PATCH", columns+"/ready", map[string]any{"category": "done"}, 200)
	for _, mode := range []string{"full", "simple"} {
		admin.want(t, "PUT", "/api/v1/projects/fair/mode", map[string]any{"mode": mode}, 200)
		for id, closed := range map[int64]bool{open: false, finished: true} {
			var c struct {
				Status, Category string
				DoneAt           string `json:"done_at"`
			}
			if err := json.Unmarshal(admin.want(t, "GET", fmt.Sprintf("/api/v1/issues/%d", id), nil, 200), &c); err != nil {
				t.Fatal(err)
			}
			if (c.DoneAt != "") != closed || (c.Category == "done") != closed {
				t.Errorf("%s: card %d is %+v, closed must be %v", mode, id, c, closed)
			}
		}
	}
}
