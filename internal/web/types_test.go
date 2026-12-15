package web

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
)

func TestKeysOverRESTAndMCP(t *testing.T) {
	srv := newTestServer(t)
	var epic, task service.TaskDTO
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Эпик", "type": "epic", "project": "infra", "author": "владелец"}, 201), &epic)
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "Баг", "type": "bug", "project": "infra", "parent": "INF-1", "author": "владелец"}, 201), &task)
	if epic.Key != "INF-1" || task.Key != "INF-2" || task.Type != "bug" || task.Parent != epic.ID {
		t.Fatalf("создание: %+v %+v", epic, task)
	}
	var d service.TaskDetailDTO
	json.Unmarshal(call(t, srv, "GET", "/api/tasks/inf-2", nil, 200), &d)
	if d.ID != task.ID || d.Relations.Parent == nil || d.Relations.Parent.Key != "INF-1" || d.Relations.Parent.Type != "epic" {
		t.Fatalf("GET по ключу: %+v", d)
	}
	call(t, srv, "GET", "/api/tasks/NOPE-1", nil, 404)
	var list struct {
		Tasks []service.TaskDTO `json:"items"`
	}
	json.Unmarshal(call(t, srv, "GET", "/api/tasks?type=bug", nil, 200), &list)
	if len(list.Tasks) != 1 || list.Tasks[0].ID != task.ID {
		t.Fatalf("фильтр type: %+v", list)
	}
	json.Unmarshal(call(t, srv, "GET", "/api/tasks?q=INF-1", nil, 200), &list)
	if len(list.Tasks) != 1 || list.Tasks[0].ID != epic.ID {
		t.Fatalf("поиск по ключу: %+v", list)
	}
	call(t, srv, "GET", "/api/tasks?type=feature", nil, 400)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "x", "project": "infra", "author": "владелец"}, 201)
	call(t, srv, "POST", "/api/tasks/INF-3/links", map[string]any{"type": "relates_to", "to": "INF-2", "author": "владелец"}, 200)
	call(t, srv, "DELETE", "/api/tasks/INF-3/links?type=relates_to&to=INF-2&author=владелец", nil, 200)

	// MCP: ключ и номер — везде.
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_task", "arguments": map[string]any{"id": "INF-2"}}))
	if isErr || !strings.Contains(txt, `"key": "INF-2"`) {
		t.Fatalf("get_task по ключу: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "update_task", "arguments": map[string]any{
		"id": "INF-3", "type": "story", "author": "claude-test", "verbose": true}}))
	if isErr || !strings.Contains(txt, `"type": "story"`) {
		t.Fatalf("update_task type: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "link_tasks", "arguments": map[string]any{
		"from": "INF-1", "type": "parent_of", "to": 3, "author": "claude-test"}}))
	if isErr {
		t.Fatalf("link_tasks ключ+номер: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_tasks", "arguments": map[string]any{"type": "story", "parent": "INF-1"}}))
	if isErr || !strings.Contains(txt, `"count": 1`) || !strings.Contains(txt, `"key": "INF-3"`) {
		t.Fatalf("list_tasks type+parent: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_task", "arguments": map[string]any{
		"title": "в эпик подзадачей", "type": "subtask", "parent": "INF-1", "project": "infra", "author": "claude-test"}}))
	if !isErr || !strings.Contains(txt, "эпик") {
		t.Fatalf("подзадача в эпике должна отклоняться: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "add_comment", "arguments": map[string]any{
		"id": "INF-404", "text": "x", "author": "claude-test"}}))
	if !isErr || !strings.Contains(txt, "INF-404") {
		t.Fatalf("неизвестный ключ: %s", txt)
	}

	// Интерфейс: ключ, иконка типа и фильтр типа.
	page := string(call(t, srv, "GET", "/backlog?type=story", nil, 200))
	if !strings.Contains(page, ">INF-3<") || !strings.Contains(page, "ti-story") || strings.Contains(page, ">INF-2<") {
		t.Fatal("бэклог с фильтром типа: нет ключа/иконки или лишняя задача")
	}
	page = string(call(t, srv, "GET", "/browse/INF-1", nil, 200))
	if !strings.Contains(page, "ti-epic") || !strings.Contains(page, "Add issue to epic") {
		t.Fatal("страница эпика по ключу")
	}
}
