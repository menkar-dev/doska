package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateProject(context.Background(), store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	h, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}, HealthSecret: testHealthSecret})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })
	return srv
}

func call(t *testing.T, srv *httptest.Server, method, path string, body any, wantCode int) []byte {
	t.Helper()
	var rd io.Reader
	// Задачи без проекта не бывает: тестам, которым проект безразличен, подставляется «infra».
	if m, ok := body.(map[string]any); ok && method == "POST" && strings.HasPrefix(path, "/api/tasks") && !strings.Contains(path[len("/api/tasks"):], "/") {
		if _, has := m["project"]; !has {
			c := map[string]any{"project": "infra"}
			for k, v := range m {
				c[k] = v
			}
			body = c
		}
	}
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, srv.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantCode {
		t.Fatalf("%s %s: %d, ждали %d: %s", method, path, resp.StatusCode, wantCode, out)
	}
	return out
}

func TestRESTRoundTrip(t *testing.T) {
	srv := newTestServer(t)
	var a, b service.TaskDTO
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{
		"title": "Первая", "project": "infra", "priority": 1, "estimate": "3", "tags": []string{"x, y"}, "create_labels": true, "author": "владелец",
	}, 201), &a)
	if a.ID == 0 || a.Status != "todo" || a.PriorityLabel != "P1" || a.Points == nil || *a.Points != 3 {
		t.Fatalf("создана %+v", a)
	}
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{
		"title": "Вторая", "blocked_by": []int64{a.ID}, "author": "claude",
	}, 201), &b)
	if len(b.OpenBlockers) != 1 {
		t.Fatalf("blocked_by при создании: %+v", b)
	}
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": " "}, 400)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "x", "estimate": 4}, 400)

	var list struct {
		Tasks []service.TaskDTO `json:"items"`
		Count int               `json:"total"`
	}
	json.Unmarshal(call(t, srv, "GET", "/api/tasks?backlog=1", nil, 200), &list)
	if list.Count != 2 || list.Tasks[0].ID != a.ID {
		t.Fatalf("бэклог %+v", list)
	}
	json.Unmarshal(call(t, srv, "GET", "/api/tasks?has_open_blockers=1", nil, 200), &list)
	if list.Count != 1 || list.Tasks[0].ID != b.ID {
		t.Fatalf("has_open_blockers %+v", list)
	}
	json.Unmarshal(call(t, srv, "GET", "/api/tasks?tag=y&project=infra", nil, 200), &list)
	if list.Count != 1 {
		t.Fatalf("tag+project %+v", list)
	}

	call(t, srv, "PATCH", "/api/tasks/1", map[string]any{"status": "in_progress", "assignee": "owner", "author": "владелец"}, 200)
	call(t, srv, "PATCH", "/api/tasks/1", map[string]any{"status": "nope"}, 400)
	call(t, srv, "PATCH", "/api/tasks/99", map[string]any{"title": "x"}, 404)
	call(t, srv, "POST", "/api/tasks/1/comments", map[string]any{"author": "claude", "text": "коммит abc123, 42 теста зелёные"}, 201)
	call(t, srv, "POST", "/api/tasks/1/links", map[string]any{"type": "blocked_by", "to": b.ID}, 400) // цикл
	call(t, srv, "POST", "/api/tasks/2/move", map[string]any{"before": a.ID}, 400)                    // #1 уже не в бэклоге
	json.Unmarshal(call(t, srv, "GET", "/api/tasks?backlog=1", nil, 200), &list)
	if list.Count != 1 || list.Tasks[0].ID != b.ID {
		t.Fatalf("после взятия #1 в работу в бэклоге %+v", list)
	}
	call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []int64{a.ID}, "status": "done"}, 200)

	var d service.TaskDetailDTO
	json.Unmarshal(call(t, srv, "GET", "/api/tasks/2", nil, 200), &d)
	if len(d.Relations.BlockedBy) != 1 || len(d.OpenBlockers) != 0 {
		t.Fatalf("связи #2 %+v, открытые блокеры %v", d.Relations, d.OpenBlockers)
	}
	last := d.Log[len(d.Log)-1].Text
	if !strings.Contains(last, "Unblocked: ") {
		t.Fatalf("последнее событие #2: %q", last)
	}
	call(t, srv, "DELETE", "/api/tasks/2/links?type=blocked_by&to=1", nil, 200)
	call(t, srv, "DELETE", "/api/tasks/2/links?type=blocked_by&to=1", nil, 404)
	call(t, srv, "GET", "/api/summary", nil, 200)
	call(t, srv, "GET", "/api/meta", nil, 200)
}

func TestPagesRender(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Эпик", "description": "**жирный** и `код`, см. #2"}, 201)
	call(t, srv, "PATCH", "/api/tasks/1", map[string]any{"status": "in_progress"}, 200)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Подзадача <script>", "parent": 1, "estimate": 2, "due": "2020-01-01"}, 201)
	for _, p := range []string{"/", "/?archived=1&assignee=mine&sort=updated", "/backlog", "/backlog?sort=score&unestimated=1", "/browse/1", "/browse/2", "/static/app.js", "/static/style.css"} {
		body := string(call(t, srv, "GET", p, nil, 200))
		if strings.Contains(body, "<script>") && !strings.HasPrefix(p, "/static") {
			if strings.Contains(body, "Подзадача <script>") {
				t.Fatalf("%s: заголовок не экранирован", p)
			}
		}
		if p == "/browse/1" && (!strings.Contains(body, "<strong>жирный</strong>") || !strings.Contains(body, "0/1 done")) {
			t.Fatalf("/browse/1 без markdown или сводки подзадач")
		}
		if p == "/backlog" && !strings.Contains(body, "due Jan 1, 2020") {
			t.Fatalf("/backlog без срока")
		}
	}
	call(t, srv, "GET", "/browse/99", nil, 404)
}

// mcpCall — JSON-RPC поверх streamable HTTP; сервер stateless и отвечает JSON.
func mcpCall(t *testing.T, srv *httptest.Server, method string, params any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, _ := http.NewRequest("POST", srv.URL+"/mcp", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("%s: %d %s", method, resp.StatusCode, raw)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s: %v: %s", method, err, raw)
	}
	if out["error"] != nil {
		t.Fatalf("%s: %v", method, out["error"])
	}
	return out["result"].(map[string]any)
}

func toolText(t *testing.T, res map[string]any) (string, bool) {
	t.Helper()
	c := res["content"].([]any)[0].(map[string]any)
	isErr, _ := res["isError"].(bool)
	return c["text"].(string), isErr
}

func TestMCP(t *testing.T) {
	srv := newTestServer(t)
	init := mcpCall(t, srv, "initialize", map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "test", "version": "0"},
	})
	if init["serverInfo"].(map[string]any)["name"] != "doska" {
		t.Fatalf("initialize: %v", init)
	}
	tools := mcpCall(t, srv, "tools/list", map[string]any{})["tools"].([]any)
	var names []string
	for _, x := range tools {
		names = append(names, x.(map[string]any)["name"].(string))
	}
	want := "list_tasks,get_task,create_task,update_task,add_comment,link_tasks,unlink_tasks,move_in_backlog," +
		"list_projects,get_workflow,list_statuses,list_labels"
	// В схемах больше нет зашитых статусов: их ключи — из get_workflow.
	raw, _ := json.Marshal(tools)
	if strings.Contains(string(raw), "waiting_device") {
		t.Fatal("в схемах инструментов остался зашитый список статусов")
	}
	for _, n := range strings.Split(want, ",") {
		if !strings.Contains(","+strings.Join(names, ",")+",", ","+n+",") {
			t.Fatalf("нет инструмента %s среди %v", n, names)
		}
	}
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_task", "arguments": map[string]any{
		"author": "claude-test", "title": "Из MCP", "estimate": 3, "value": 4, "priority": "P1", "project": "infra", "verbose": true,
	}}))
	if isErr || !strings.Contains(txt, `"title": "Из MCP"`) {
		t.Fatalf("create_task: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_task", "arguments": map[string]any{"title": "без автора", "project": "infra"}}))
	if !isErr || !strings.Contains(txt, "author") {
		t.Fatalf("без author должна быть ошибка инструмента: %s", txt)
	}
	toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_task", "arguments": map[string]any{
		"author": "claude-test", "title": "Вторая", "blocked_by": []int{1}, "estimate": 1, "project": "infra"}}))
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "link_tasks", "arguments": map[string]any{
		"author": "claude-test", "from": 1, "type": "blocked_by", "to": 2}}))
	if !isErr || !strings.Contains(txt, "cycle") {
		t.Fatalf("цикл через MCP: %s", txt)
	}
	txt, _ = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "update_task", "arguments": map[string]any{
		"author": "claude-test", "id": 1, "status": "done", "comment": "коммит abc"}}))
	if !strings.Contains(txt, `"status": "done"`) {
		t.Fatalf("update_task: %s", txt)
	}
	txt, _ = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_tasks", "arguments": map[string]any{"backlog": true}}))
	if !strings.Contains(txt, `"count": 1`) || !strings.Contains(txt, "Вторая") {
		t.Fatalf("list_tasks backlog: %s", txt)
	}
	txt, _ = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_task", "arguments": map[string]any{"id": 2, "verbose": true}}))
	if !strings.Contains(txt, "Unblocked: ") || !strings.Contains(txt, `"blocked_by"`) {
		t.Fatalf("get_task: %s", txt)
	}
}

// Задача без проекта отвергается текстом сервиса, а не сырым отказом триггера.
func TestRESTCreateRequiresProject(t *testing.T) {
	srv := newTestServer(t)
	out := call(t, srv, "POST", "/api/tasks", map[string]any{"title": "x", "author": "a", "project": ""}, 400)
	if !strings.Contains(string(out), `project \"\" does not exist`) {
		t.Fatalf("ждали отказ про проект: %s", out)
	}
}
