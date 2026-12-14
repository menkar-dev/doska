package web

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

func TestVersionsOverRESTAndMCP(t *testing.T) {
	srv := newTestServer(t)
	var v1, v2 store.Version
	json.Unmarshal(call(t, srv, "POST", "/api/projects/infra/versions", map[string]any{"name": "1.0", "release_date": "2026-12-10", "author": "владелец"}, 201), &v1)
	json.Unmarshal(call(t, srv, "POST", "/api/projects/infra/versions", map[string]any{"name": "1.1", "author": "владелец"}, 201), &v2)
	call(t, srv, "POST", "/api/projects/infra/versions", map[string]any{"name": "1.0", "author": "владелец"}, 409)
	var tk service.TaskDTO
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "a", "project": "infra", "fix_version": v1.ID, "estimate": 3, "author": "владелец"}, 201), &tk)
	if tk.FixVersion != "1.0" {
		t.Fatalf("создание с версией: %+v", tk)
	}
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "b", "project": "infra", "fix_version": "1.0", "author": "владелец"}, 201)
	var list struct {
		Tasks []service.TaskDTO `json:"items"`
	}
	json.Unmarshal(call(t, srv, "GET", "/api/tasks?fix_version="+store.Itoa(v1.ID), nil, 200), &list)
	if len(list.Tasks) != 2 {
		t.Fatalf("фильтр fix_version: %d", len(list.Tasks))
	}
	body := call(t, srv, "POST", "/api/versions/"+store.Itoa(v1.ID)+"/release", map[string]any{"author": "владелец"}, 409)
	if !strings.Contains(string(body), `"confirm_required":true`) || !strings.Contains(string(body), `"count":2`) {
		t.Fatalf("выпуск без выбора: %s", body)
	}

	// MCP: список, заведение, смена версии задачи по имени, выпуск с переносом.
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_versions", "arguments": map[string]any{"project": "infra"}}))
	if isErr || !strings.Contains(txt, `"name": "1.1"`) || !strings.Contains(txt, `"tasks": 2`) {
		t.Fatalf("list_versions: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_version", "arguments": map[string]any{
		"project": "infra", "name": "2.0", "author": "claude-test"}}))
	if isErr || !strings.Contains(txt, `"name": "2.0"`) {
		t.Fatalf("create_version: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "update_task", "arguments": map[string]any{
		"id": "INF-1", "fix_version": "2.0", "author": "claude-test", "verbose": true}}))
	if isErr || !strings.Contains(txt, `"fix_version": "2.0"`) {
		t.Fatalf("update_task fix_version: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "release_version", "arguments": map[string]any{
		"version": "1.0", "project": "infra", "author": "claude-test"}}))
	if !isErr || !strings.Contains(txt, "1 unfinished issues") {
		t.Fatalf("release_version без выбора: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "release_version", "arguments": map[string]any{
		"version": store.Itoa(v1.ID), "move_unfinished_to": "next", "author": "claude-test"}}))
	if isErr || !strings.Contains(txt, `"moved_to": "1.1"`) || !strings.Contains(txt, `"status": "released"`) {
		t.Fatalf("release_version: %s", txt)
	}

	// Интерфейс: страница релизов и поле на задаче.
	page := string(call(t, srv, "GET", "/releases?project=infra", nil, 200))
	for _, want := range []string{"released", "data-release=\"" + store.Itoa(v2.ID) + "\"", "Create release", "to &#34;2.0&#34;"} {
		if !strings.Contains(page, want) {
			t.Fatalf("страница релизов: нет %q", want)
		}
	}
	page = string(call(t, srv, "GET", "/browse/INF-2", nil, 200))
	if !strings.Contains(page, `data-field="fix_version"`) || !strings.Contains(page, `<span class="ver">1.1</span>`) {
		t.Fatal("страница задачи: нет релиза")
	}
	page = string(call(t, srv, "GET", "/backlog?project=infra", nil, 200))
	if !strings.Contains(page, `aria-label="Release"`) {
		t.Fatal("бэклог проекта: нет фильтра по релизу")
	}
}
