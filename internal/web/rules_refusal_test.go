package web

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

type ruledCard struct {
	ID        int64
	Status    string
	SprintID  *int64 `json:"sprint_id"`
	UpdatedAt string `json:"updated_at"`
}

func (e *extEnv) get(t *testing.T, id int64) (c ruledCard) {
	t.Helper()
	store.Must(t, json.Unmarshal(e.owner.want(t, "GET", fmt.Sprintf("/api/v1/issues/%d", id), nil, 200), &c))
	return c
}

func (e *extEnv) patch(t *testing.T, id int64, body map[string]any, code int) string {
	t.Helper()
	return string(e.owner.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), body, code))
}

func (e *extEnv) list(t *testing.T, project, field, mode string) {
	t.Helper()
	e.owner.want(t, "PUT", "/api/v1/projects/"+project+"/checklists", map[string]any{field: map[string]any{"enabled": true, "mode": mode}}, 200)
}

func rulesIn(t *testing.T, body string) []string {
	t.Helper()
	var v struct{ Rules []string }
	store.Must(t, json.Unmarshal([]byte(body), &v))
	return v.Rules
}

func TestProjectMoveAsksTheRulesOfBoth(t *testing.T) {
	e := newExtEnv(t)
	e.list(t, "infra", "cf_dod", "block")
	e.install(t, "gate", "1.0.0", `if e.to.category == "done" and e.issue.title:find("untested") then return doska.refuse("Not tested") end`)
	e.use(t, "gate", "infra", false)

	id := e.card(t, "a")
	e.patch(t, id, map[string]any{"fields": map[string]any{"cf_dod": map[string]any{"add": []map[string]any{{"text": "Tests", "required": true}}}}}, 200)
	e.move(t, id, "in_progress", false, 200)
	if out := e.patch(t, id, map[string]any{"project": "other", "status": "done"}, 400); !slices.Equal(rulesIn(t, out), []string{"close.dod"}) {
		t.Errorf("closed while it leaves: %s", out)
	}
	e.patch(t, id, map[string]any{"project": "other"}, 200)
	e.move(t, id, "done", false, 200)
	if out := e.patch(t, id, map[string]any{"project": "infra"}, 400); !slices.Equal(rulesIn(t, out), []string{"close.dod"}) {
		t.Errorf("comes in closed: %s", out)
	}

	x := e.card(t, "untested")
	e.move(t, x, "in_progress", false, 200)
	if out := e.patch(t, x, map[string]any{"project": "other", "status": "done"}, 400); !strings.Contains(out, "Not tested") {
		t.Errorf("an extension of the old project: %s", out)
	}
	e.patch(t, x, map[string]any{"project": "other"}, 200)
	e.move(t, x, "done", false, 200)
	if out := e.patch(t, x, map[string]any{"project": "infra"}, 400); !strings.Contains(out, "Not tested") {
		t.Errorf("an extension of the new project: %s", out)
	}
}

func TestPlanTakesNoUndoFlag(t *testing.T) {
	e := newExtEnv(t)
	var sp struct{ ID int64 }
	json.Unmarshal(e.owner.want(t, "POST", "/api/v1/sprints", map[string]any{"name": "S1"}, 201), &sp)
	id := e.card(t, "a")
	e.move(t, id, "in_progress", false, 200)
	e.patch(t, id, map[string]any{"sprint": "S1"}, 200)
	c := e.get(t, id)
	seen := map[string]string{fmt.Sprint(id): c.UpdatedAt}
	path := fmt.Sprintf("/api/v1/sprints/%d/plan", sp.ID)
	e.owner.want(t, "POST", path, map[string]any{"remove": []int64{id}, "undo": true, "if_updated_at": seen}, 400)
	if got := e.get(t, id); got.SprintID == nil || got.Status != "in_progress" {
		t.Fatalf("after the refusal: %+v", got)
	}
	e.owner.want(t, "POST", "/api/v1/issues/undo-move", map[string]any{"ids": []int64{id}, "if_updated_at": seen}, 200)
	if got := e.get(t, id); got.SprintID != nil || got.Status != "in_progress" {
		t.Fatalf("after the undo: %+v", got)
	}
}

func TestCompletingASprintLeavesArchivedProjects(t *testing.T) {
	e := newExtEnv(t)
	var sp struct{ ID int64 }
	json.Unmarshal(e.owner.want(t, "POST", "/api/v1/sprints", map[string]any{"name": "S1"}, 201), &sp)
	var far struct{ ID int64 }
	json.Unmarshal(e.owner.want(t, "POST", "/api/v1/issues", map[string]any{"title": "far", "project": "other", "sprint": "S1"}, 201), &far)
	near := e.card(t, "near")
	e.patch(t, near, map[string]any{"sprint": "S1"}, 200)
	e.owner.want(t, "POST", fmt.Sprintf("/api/v1/sprints/%d/start", sp.ID), map[string]any{}, 200)
	e.owner.want(t, "POST", "/api/v1/projects/other/archive", map[string]any{"confirm": true}, 200)
	was, history := e.get(t, far.ID), e.history(t, far.ID)

	var res struct {
		Moved    []struct{ ID int64 }
		Archived []struct{ ID int64 } `json:"archived_kept"`
	}
	json.Unmarshal(e.owner.want(t, "POST", fmt.Sprintf("/api/v1/sprints/%d/complete", sp.ID), map[string]any{"move_to": "backlog"}, 200), &res)
	if len(res.Moved) != 1 || res.Moved[0].ID != near || len(res.Archived) != 1 || res.Archived[0].ID != far.ID {
		t.Errorf("answer: %+v", res)
	}
	now := e.get(t, far.ID)
	if now.Status != was.Status || now.SprintID == nil || *now.SprintID != sp.ID || now.UpdatedAt != was.UpdatedAt || e.history(t, far.ID) != history {
		t.Errorf("an issue of the archived project: %+v, was %+v", now, was)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM audit WHERE text LIKE '%archived projects stayed%'`); n != 1 {
		t.Errorf("audit lines: %d", n)
	}
	// restored, it goes on as any other
	e.owner.want(t, "POST", "/api/v1/projects/other/unarchive", map[string]any{}, 200)
	e.patch(t, far.ID, map[string]any{"sprint": ""}, 200)
	if now := e.get(t, far.ID); now.SprintID != nil {
		t.Errorf("restored: %+v", now)
	}
}

func TestOnlyAPersonLoosensChecklists(t *testing.T) {
	e := newExtEnv(t)
	put := func(mode string, enabled bool, code int) {
		t.Helper()
		body := map[string]any{"cf_dod": map[string]any{"enabled": enabled, "mode": mode}}
		if got, out := asAgent(t, e.srv, "PUT", "/api/v1/projects/infra/checklists?author=claude-test", body); got != code || code == 403 && !strings.Contains(string(out), "err.checklist.person") {
			t.Errorf("%s %v: %d, want %d: %s", mode, enabled, got, code, out)
		}
	}
	put("warn", true, 200)
	put("block", true, 200)
	put("block", true, 200)
	put("warn", true, 403)
	put("none", true, 403)
	put("block", false, 403)
	e.owner.want(t, "PUT", "/api/v1/projects/infra/checklists", map[string]any{"cf_dod": map[string]any{"enabled": false, "mode": "none"}}, 200)
}

func TestExtensionsSleepInASimpleProject(t *testing.T) {
	e := newExtEnv(t)
	e.install(t, "gate", "1.0.0", `if e.to.category ~= "backlog" then return doska.refuse("No") end`)
	e.use(t, "gate", "infra", true)
	id := e.card(t, "a")
	e.move(t, id, "in_progress", false, 400)
	mode := func(m string) {
		e.owner.want(t, "PUT", "/api/v1/projects/infra/mode", map[string]any{"mode": m}, 200)
	}
	const path = "/api/v1/projects/infra/mode?author=claude-test"
	for _, m := range []string{"simple", " simple "} {
		if code, out := asAgent(t, e.srv, "PUT", path, map[string]any{"mode": m}); code != 403 || !strings.Contains(string(out), "err.project.mode_person") {
			t.Errorf("an agent puts the rules to sleep: %d %s", code, out)
		}
	}
	mode("simple")
	e.move(t, id, "in_progress", false, 200)
	e.owner.want(t, "POST", "/api/v1/issues", map[string]any{"title": "b", "project": "infra", "status": "in_progress"}, 201)
	mode("full")
	e.move(t, id, "todo", false, 200)
	e.move(t, id, "in_progress", false, 400)
}

func TestRefusalsNameTheirRuleEverywhere(t *testing.T) {
	srv := newTestServer(t)
	var c struct{ ID int64 }
	json.Unmarshal(call(t, srv, "POST", "/api/v1/issues", map[string]any{"title": "a", "project": "infra", "author": "claude-dev"}, 201), &c)
	call(t, srv, "PUT", "/api/v1/projects/infra/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "warn"}, "cf_dod": map[string]any{"enabled": true, "mode": "block"}}, 200)
	item := map[string]any{"add": []map[string]any{{"text": "Spec", "required": true}}}
	path := fmt.Sprintf("/api/v1/issues/%d", c.ID)
	call(t, srv, "PATCH", path, map[string]any{"fields": map[string]any{"cf_dor": item, "cf_dod": item}, "author": "claude-dev"}, 200)

	var out struct {
		Rules []string
		Unmet []struct{ Rule string }
	}
	json.Unmarshal(call(t, srv, "PATCH", path, map[string]any{"status": "in_progress", "author": "claude-dev"}, 409), &out)
	if !slices.Equal(out.Rules, []string{"start.dor"}) || len(out.Unmet) != 1 || out.Unmet[0].Rule != "start.dor" {
		t.Errorf("REST: %+v", out)
	}
	if got := rulesIn(t, string(call(t, srv, "POST", "/api/v1/issues", map[string]any{"title": "b", "project": "infra", "status": "in_progress", "author": "claude-dev"}, 400))); !slices.Equal(got, []string{"create.status.backlog"}) {
		t.Errorf("creation: %v", got)
	}
	var many struct{ Failures []struct{ Rules []string } }
	for name, c := range map[string]struct {
		path string
		body map[string]any
	}{
		"bulk":    {"/api/v1/issues/bulk", map[string]any{"ids": []int64{c.ID}, "status": "in_progress", "author": "claude-dev"}},
		"command": {"/api/v1/command", map[string]any{"ids": []int64{c.ID}, "command": "state In Progress", "author": "claude-dev"}},
	} {
		json.Unmarshal(call(t, srv, "POST", c.path, c.body, 409), &many)
		if len(many.Failures) != 1 || !slices.Equal(many.Failures[0].Rules, []string{"start.dor"}) {
			t.Errorf("%s: %+v", name, many)
		}
	}
	for _, lang := range []string{"en", "ru"} {
		res := mcpCall(t, srv, "tools/call", map[string]any{"name": "update_task", "arguments": map[string]any{
			"id": c.ID, "status": "in_progress", "author": "claude-dev", "lang": lang}})
		text, isErr := toolText(t, res)
		b, _ := json.Marshal(res["structuredContent"])
		if !isErr || !strings.Contains(text, "Spec") || !slices.Equal(rulesIn(t, string(b)), []string{"start.dor"}) {
			t.Errorf("MCP %s: %v %s %s", lang, isErr, text, b)
		}
		res = mcpCall(t, srv, "tools/call", map[string]any{"name": "bulk_update", "arguments": map[string]any{
			"ids": []any{c.ID}, "status": "in_progress", "author": "claude-dev", "lang": lang}})
		many.Failures = nil
		b, _ = json.Marshal(res["structuredContent"])
		json.Unmarshal(b, &many)
		if len(many.Failures) != 1 || !slices.Equal(many.Failures[0].Rules, []string{"start.dor"}) {
			t.Errorf("MCP bulk %s: %s", lang, b)
		}
	}
}

func TestDoneOpensAgainIntoTheBacklog(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/v1/sprints", map[string]any{"name": "S1", "author": "claude-dev"}, 201)
	x := nsNew(t, srv, map[string]any{"project": "infra", "sprint": "S1"})
	call(t, srv, "POST", "/api/v1/sprints/1/start", map[string]any{"author": "claude-dev"}, 200)

	path := fmt.Sprintf("/api/v1/issues/%d", x.ID)
	offered := func() []string {
		t.Helper()
		var d struct {
			Allowed []struct{ Key string } `json:"allowed_statuses"`
		}
		json.Unmarshal(call(t, srv, "GET", path, nil, 200), &d)
		if len(d.Allowed) == 0 {
			t.Fatal("no statuses in the answer")
		}
		var keys []string
		for _, s := range d.Allowed {
			keys = append(keys, s.Key)
		}
		return keys
	}
	if got := offered(); slices.Contains(got, "todo") {
		t.Errorf("an open issue of a sprint is offered the backlog: %v", got)
	}
	nsPatch(t, srv, x.ID, map[string]any{"status": "done"}, 200)
	if got := offered(); !slices.Contains(got, "todo") {
		t.Errorf("a done one is not: %v", got)
	}
	nsPatch(t, srv, x.ID, map[string]any{"status": "todo"}, 200)
	if got := nsGet(t, srv, x.ID); got.Category != "backlog" || got.SprintID != nil {
		t.Errorf("%+v", got)
	}
}
