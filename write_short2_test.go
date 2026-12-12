package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func shortTool(t *testing.T, m func(string, map[string]any) (string, bool), name string, args map[string]any) map[string]any {
	t.Helper()
	txt, bad := m(name, args)
	if bad {
		t.Fatalf("%s: %s", name, txt)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(txt), &out); err != nil {
		t.Fatalf("%s: %v: %s", name, err, txt)
	}
	return out
}

// Спринт двигает статус задачи из Backlog: статус попадает в changed, хотя его не просили.
func TestShortSprintMovesStatus(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "T", "project": "infra", "author": "claude-test"}, 201)
	call(t, srv, "POST", "/api/sprints", map[string]any{"goal": "g", "capacity": 5, "author": "владелец"}, 201)
	var out map[string]any
	json.Unmarshal(call(t, srv, "PATCH", "/api/tasks/INF-1?short=1", map[string]any{"sprint": "next", "author": "claude-test"}, 200), &out)
	if !hasAll(strs(out["changed"]), "sprint", "status") || out["status"] != "ready" {
		t.Fatalf("sprint → status: %v", out)
	}
}

// Чеклист в warn: повторная отметка — ignored; ack_warnings даёт warnings в коротком ответе.
func TestShortChecklistAndWarnings(t *testing.T) {
	_, srv := checklistBoard(t)
	call(t, srv, "PUT", "/api/projects/alpha/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "warn"}}, 200)
	id := newTaskIn(t, srv, "alpha")
	items := addItems(t, srv, id, "cf_dod")
	tool := func(name string, args map[string]any) (string, bool) {
		return toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": name, "arguments": args}))
	}
	chk := map[string]any{"id": id, "author": "claude-dev", "check": map[string][]string{"cf_dod": {items["Tests green"]}}}
	if o := shortTool(t, tool, "update_task", chk); !hasKey(strs(o["changed"]), "check") {
		t.Fatalf("первая отметка: %v", o)
	}
	if o := shortTool(t, tool, "update_task", chk); !hasKey(strs(o["ignored"]), "check") || len(strs(o["changed"])) != 0 {
		t.Fatalf("повторная отметка: %v", o)
	}
	id2 := newTaskIn(t, srv, "alpha")
	addItems(t, srv, id2, "cf_dod")
	call(t, srv, "PATCH", "/api/tasks/"+itoa(id2), map[string]any{"status": "in_progress"}, 200)
	o := shortTool(t, tool, "update_task", map[string]any{"id": id2, "author": "claude-dev", "status": "done", "ack_warnings": true})
	w, _ := o["warnings"].([]any)
	if len(w) != 1 || !strings.Contains(w[0].(string), "Tests green") || !hasKey(strs(o["changed"]), "status") {
		t.Fatalf("ack_warnings: %v", o)
	}
}

// Повторная связь — ignored; REST parent попадает в changed, повтор — в ignored; пробельный comment не changed.
func TestShortLinkParentComment(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Э", "project": "infra", "type": "epic", "author": "claude-test"}, 201)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Т", "project": "infra", "author": "claude-test"}, 201)
	short := func(method, path string, body map[string]any, code int) map[string]any {
		var o map[string]any
		json.Unmarshal(call(t, srv, method, path+"?short=1", body, code), &o)
		return o
	}
	link := map[string]any{"type": "relates_to", "to": "INF-2", "author": "claude-test"}
	if o := short("POST", "/api/tasks/INF-1/links", link, 200); !hasKey(strs(o["changed"]), "link") {
		t.Fatalf("первая связь: %v", o)
	}
	if o := short("POST", "/api/tasks/INF-1/links", link, 200); !hasKey(strs(o["ignored"]), "link") || len(strs(o["changed"])) != 0 {
		t.Fatalf("повторная связь: %v", o)
	}
	p := map[string]any{"parent": "INF-1", "author": "claude-test"}
	if o := short("PATCH", "/api/tasks/INF-2", p, 200); !hasKey(strs(o["changed"]), "parent") {
		t.Fatalf("parent применён: %v", o)
	}
	if o := short("PATCH", "/api/tasks/INF-2", p, 200); !hasKey(strs(o["ignored"]), "parent") {
		t.Fatalf("parent повторно: %v", o)
	}
	o := short("PATCH", "/api/tasks/INF-2", map[string]any{"comment": "   ", "refs": "x", "author": "claude-test"}, 200)
	if hasKey(strs(o["changed"]), "comment") || !hasKey(strs(o["changed"]), "refs") {
		t.Fatalf("пробельный comment: %v", o)
	}
}

// «До» читается в транзакции правки и полностью оформлено (теги, родитель), а bulk читает одним списком.
func TestUpdateWithBeforeSnapshot(t *testing.T) {
	st, err := openMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := st.CreateProject(ctx, ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	id := mk(t, st, "T", func(n *NewTask) { n.Project = "infra"; n.Tags = []string{"a"}; n.CreateLabels = true })
	tags := []string{"b"}
	st.CreateProject(ctx, ProjectInput{Key: "web", Author: "test"})
	before, after, err := st.UpdateWithBefore(ctx, id, Patch{Tags: &tags, CreateLabels: true, Author: "claude-test"})
	if err != nil || before == nil || after == nil {
		t.Fatalf("%v %v %v", before, after, err)
	}
	if strings.Join(before.Tags, ",") != "a" || strings.Join(after.Tags, ",") != "b" {
		t.Fatalf("до %v, после %v", before.Tags, after.Tags)
	}
}
