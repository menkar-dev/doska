package web

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// A workflow without a queue status: To Do is the backlog outside a sprint and the queue inside one.
func noQueueFlow(name string) map[string]any {
	st := func(key, label, category string) map[string]any {
		return map[string]any{"key": key, "label": label, "category": category}
	}
	var tr []map[string]string
	for _, p := range [][2]string{{"to_do", "in_progress"}, {"to_do", "cancelled"}, {"in_progress", "to_do"}, {"in_progress", "review"},
		{"review", "in_progress"}, {"review", "to_do"}, {"review", "done"}, {"done", "to_do"}, {"cancelled", "to_do"}} {
		tr = append(tr, map[string]string{"from": p[0], "to": p[1]})
	}
	return map[string]any{"name": name, "author": "claude-test", "transitions": tr, "statuses": []map[string]any{
		st("to_do", "To Do", "backlog"), st("in_progress", "In Progress", "active"), st("review", "Code Review", "active"),
		st("done", "Done", "done"), st("cancelled", "Won't Do", "cancelled")}}
}

type nqEnv struct {
	t      *testing.T
	srv    *httptest.Server
	s1, s2 int64 // S1 is running, S2 is planned
}

// Projects flat and flat2 work by one workflow without a queue, plain by another; infra has the default one, with a queue.
func newNoQueueEnv(t *testing.T) *nqEnv {
	t.Helper()
	e := &nqEnv{t: t, srv: newTestServer(t)}
	var wf struct{ ID int64 }
	for name, projects := range map[string][]string{"Flat": {"flat", "flat2"}, "Plain": {"plain"}} {
		json.Unmarshal(call(t, e.srv, "POST", "/api/v1/workflows", noQueueFlow(name), 201), &wf)
		for _, p := range projects {
			call(t, e.srv, "POST", "/api/v1/projects", map[string]any{"key": p, "name": p, "workflow_id": wf.ID, "author": "claude-test"}, 201)
		}
	}
	e.s1, e.s2 = e.sprint("S1"), e.sprint("S2")
	call(t, e.srv, "POST", fmt.Sprintf("/api/v1/sprints/%d/start", e.s1), map[string]any{"author": "claude-test"}, 200)
	return e
}

func (e *nqEnv) sprint(name string) int64 {
	e.t.Helper()
	var sp struct{ ID int64 }
	json.Unmarshal(call(e.t, e.srv, "POST", "/api/v1/sprints", map[string]any{"name": name, "author": "claude-test"}, 201), &sp)
	return sp.ID
}

// started: the issue is moved to In Progress after it is created
func (e *nqEnv) issue(project, sprint string, started bool) nsTask {
	e.t.Helper()
	body := map[string]any{"project": project}
	if sprint != "" {
		body["sprint"] = sprint
	}
	x := nsNew(e.t, e.srv, body)
	if started {
		nsPatch(e.t, e.srv, x.ID, map[string]any{"status": "in_progress"}, 200)
	}
	return x
}

func (e *nqEnv) want(what string, id int64, status string, sprint int64) {
	e.t.Helper()
	got := nsGet(e.t, e.srv, id)
	in := int64(0)
	if got.SprintID != nil {
		in = *got.SprintID
	}
	if got.Status != status || in != sprint {
		e.t.Errorf("%s: %s is %s in sprint %d, want %s in %d", what, got.Key, got.Status, in, status, sprint)
	}
}

func (e *nqEnv) page(path, lang string) string {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+path, nil)
	if lang != "" {
		req.AddCookie(&http.Cookie{Name: langCookie, Value: lang})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		e.t.Fatalf("GET %s: %d", path, resp.StatusCode)
	}
	return string(body)
}

func TestNoQueueSprintTakesToDo(t *testing.T) {
	e := newNoQueueEnv(t)
	srv := e.srv
	x := nsNew(t, srv, map[string]any{"project": "flat", "sprint": "S1", "status": "to_do"})
	e.want("created", x.ID, "to_do", e.s1)

	a := e.issue("flat", "", true)
	nsPatch(t, srv, a.ID, map[string]any{"sprint": "S1", "status": "to_do"}, 200)
	e.want("edit, started outside", a.ID, "to_do", e.s1)
	nsPatch(t, srv, a.ID, map[string]any{"status": "in_progress"}, 200)
	nsPatch(t, srv, a.ID, map[string]any{"sprint": "S2", "status": "to_do"}, 200)
	e.want("edit, started in a sprint", a.ID, "to_do", e.s2)

	b, c := e.issue("flat", "", true), e.issue("flat", "S2", true)
	call(t, srv, "POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{b.ID, c.ID}, "sprint": "S1", "status": "to_do", "author": "claude-test"}, 200)
	e.want("bulk", b.ID, "to_do", e.s1)
	e.want("bulk", c.ID, "to_do", e.s1)

	d := e.issue("flat", "", true)
	call(t, srv, "POST", "/api/v1/command", map[string]any{"ids": []int64{d.ID}, "command": "sprint S1 state to_do", "author": "claude-test"}, 200)
	e.want("command", d.ID, "to_do", e.s1)

	tool := func(name string, args map[string]any) (string, bool) {
		t.Helper()
		args["author"] = "claude-test"
		return toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": name, "arguments": args}))
	}
	var made struct{ ID int64 }
	text, isErr := tool("create_task", map[string]any{"title": "Invented", "project": "flat", "sprint": "S1", "status": "to_do"})
	if json.Unmarshal([]byte(text), &made); isErr || made.ID == 0 {
		t.Fatalf("MCP create: %s", text)
	}
	e.want("MCP create", made.ID, "to_do", e.s1)
	f, g, h := e.issue("flat", "", true), e.issue("flat", "", true), e.issue("flat", "", true)
	for what, m := range map[string]struct {
		id   int64
		tool string
		args map[string]any
	}{
		"MCP update":  {f.ID, "update_task", map[string]any{"id": f.ID, "sprint": "S1", "status": "to_do"}},
		"MCP bulk":    {g.ID, "bulk_update", map[string]any{"ids": []any{g.ID}, "sprint": "S1", "status": "to_do"}},
		"MCP command": {h.ID, "apply_command", map[string]any{"ids": []any{h.ID}, "command": "sprint S1 state to_do"}},
	} {
		if text, isErr := tool(m.tool, m.args); isErr {
			t.Errorf("%s: %s", what, text)
		}
		e.want(what, m.id, "to_do", e.s1)
	}

	// planning and its undo
	i := e.issue("flat", "", false)
	plan := fmt.Sprintf("/api/v1/sprints/%d/plan", e.s1)
	call(t, srv, "POST", plan, map[string]any{"add": []int64{i.ID}, "author": "claude-test"}, 200)
	e.want("planned", i.ID, "to_do", e.s1)
	nsPatch(t, srv, i.ID, map[string]any{"status": "in_progress"}, 200)
	call(t, srv, "POST", plan, map[string]any{"remove": []int64{i.ID}, "author": "claude-test"}, 200)
	e.want("started, out of the sprint", i.ID, "to_do", 0)
	var seen struct {
		UpdatedAt string `json:"updated_at"`
	}
	json.Unmarshal(call(t, srv, "GET", fmt.Sprintf("/api/v1/issues/%d", i.ID), nil, 200), &seen)
	call(t, srv, "POST", "/api/v1/issues/undo-move", map[string]any{"ids": []int64{i.ID}, "if_updated_at": map[string]string{fmt.Sprint(i.ID): seen.UpdatedAt}, "author": "claude-test"}, 200)
	e.want("undone", i.ID, "in_progress", e.s1)

	// finished work opened again stays in its sprint; a sprint that ends lets To Do go as it is
	nsPatch(t, srv, i.ID, map[string]any{"status": "review"}, 200)
	nsPatch(t, srv, i.ID, map[string]any{"status": "done"}, 200)
	nsPatch(t, srv, i.ID, map[string]any{"status": "to_do"}, 200)
	e.want("opened again", i.ID, "to_do", e.s1)
	call(t, srv, "POST", fmt.Sprintf("/api/v1/sprints/%d/complete", e.s1), map[string]any{"move_to": "next", "author": "claude-test"}, 200)
	e.want("carried over", i.ID, "to_do", e.s2)

	// no sprint is planned: the issue waits for the next one, and the new sprint takes it as it is
	call(t, srv, "POST", fmt.Sprintf("/api/v1/sprints/%d/start", e.s2), map[string]any{"author": "claude-test"}, 200)
	j := nsNew(t, srv, map[string]any{"project": "flat", "sprint": "next"})
	if got := nsGet(t, srv, j.ID); !got.Next || got.SprintID != nil || got.Status != "to_do" {
		t.Errorf("marked for the next sprint: %+v", got)
	}
	e.want("taken by the new sprint", j.ID, "to_do", e.sprint("S3"))
}

func TestNoQueueMoveToAnotherProject(t *testing.T) {
	e := newNoQueueEnv(t)
	srv := e.srv
	a := e.issue("flat", "S1", false)
	nsPatch(t, srv, a.ID, map[string]any{"project": "flat2"}, 200)
	e.want("the same workflow", a.ID, "to_do", e.s1)
	nsPatch(t, srv, a.ID, map[string]any{"project": "plain"}, 200)
	e.want("another workflow without a queue", a.ID, "to_do", e.s1)

	b := e.issue("flat", "S1", true)
	nsPatch(t, srv, b.ID, map[string]any{"project": "plain", "status": "to_do"}, 200)
	e.want("started, To Do named", b.ID, "to_do", e.s1)

	c := e.issue("infra", "S1", false)
	e.want("a workflow with a queue", c.ID, "ready", e.s1)
	nsPatch(t, srv, c.ID, map[string]any{"project": "flat", "status": "to_do"}, 200)
	e.want("out of a workflow with a queue", c.ID, "to_do", e.s1)

	// into a workflow with a queue: what waited in a sprint waits in its queue; its backlog takes no issue of a sprint, as before
	d := e.issue("flat", "S1", false)
	if out := string(nsPatch(t, srv, d.ID, map[string]any{"project": "infra", "status": "todo"}, 400)); !slices.Equal(rulesIn(t, out), []string{"sprint.enter.no_backlog"}) {
		t.Errorf("the backlog of a workflow with a queue: %s", out)
	}
	nsPatch(t, srv, d.ID, map[string]any{"project": "infra"}, 200)
	e.want("into a workflow with a queue", d.ID, "ready", e.s1)
}
