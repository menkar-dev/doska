package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// Имена-выборы зарезервированы; имя по умолчанию — первое свободное.
func TestReservedNamesAndDefaultSprintName(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	for _, n := range []string{"backlog", "Next", "new", "none", "-", "active", "#5", "12"} {
		if _, err := s.CreateSprint(ctx, store.SprintInput{Name: store.Ptr(n), Author: "test"}); err == nil {
			t.Errorf("спринт %q принят", n)
		}
		if _, err := s.CreateVersion(ctx, "infra", store.VersionInput{Name: store.Ptr(n), Author: "test"}); err == nil {
			t.Errorf("версия %q принята", n)
		}
	}
	store.MkSprint(t, s, "infra", "Sprint 2", 0)
	a, err := s.CreateSprint(ctx, store.SprintInput{Author: "test"})
	if err != nil || a.Name != "Sprint 3" {
		t.Fatalf("имя по умолчанию: %v %+v", err, a)
	}
	b, err := s.CreateSprint(ctx, store.SprintInput{Author: "test"})
	if err != nil || b.Name != "Sprint 4" {
		t.Fatalf("второе имя по умолчанию: %v %+v", err, b)
	}
	// Неизвестный ?project — страница, а не ошибка шаблона.
	srv := newTestServer(t)
	call(t, srv, "GET", "/sprints?project=nope", nil, 200)
	for _, path := range []string{"/releases?project=nope"} {
		if page := string(call(t, srv, "GET", path, nil, 200)); !strings.Contains(page, `There is no project &#34;nope&#34;`) {
			t.Errorf("%s: нет сообщения о неизвестном проекте", path)
		}
	}
	call(t, srv, "GET", "/?project=nope&sprint=active", nil, 404)
}

func TestSprintsOverRESTAndMCP(t *testing.T) {
	srv := newTestServer(t)
	var sp store.Sprint
	json.Unmarshal(call(t, srv, "POST", "/api/sprints", map[string]any{"goal": "цель", "capacity": 5, "author": "владелец"}, 201), &sp)
	if sp.Name != "Sprint 1" || sp.State != "planned" || *sp.Capacity != 5 {
		t.Fatalf("создание: %+v", sp)
	}
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "a", "project": "infra", "estimate": 3, "sprint": sp.ID, "author": "владелец"}, 201)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "b", "project": "infra", "estimate": 2, "author": "владелец"}, 201)

	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "start_sprint", "arguments": map[string]any{
		"sprint": "Sprint 1", "end_date": "2099-01-01", "author": "claude-test"}}))
	if isErr || !strings.Contains(txt, `"state": "active"`) || !strings.Contains(txt, `"committed": 3`) {
		t.Fatalf("start_sprint: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "update_task", "arguments": map[string]any{
		"id": "INF-2", "sprint": "active", "author": "claude-test", "verbose": true}}))
	if isErr || !strings.Contains(txt, `"sprint": "Sprint 1"`) {
		t.Fatalf("update_task sprint=active: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_tasks", "arguments": map[string]any{"sprint": "active"}}))
	if isErr || !strings.Contains(txt, `"count": 2`) {
		t.Fatalf("list_tasks sprint=active: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_sprint", "arguments": map[string]any{"sprint": "active", "project": "infra"}}))
	if isErr || !strings.Contains(txt, `"remaining": 5`) || !strings.Contains(txt, `"key": "INF-1"`) {
		t.Fatalf("get_sprint: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_sprints", "arguments": map[string]any{"project": "infra"}}))
	if isErr || !strings.Contains(txt, `"points": 5`) {
		t.Fatalf("list_sprints: %s", txt)
	}

	// Интерфейс: страница спринтов с burndown и доска спринта с колонкой бэклога.
	page := string(call(t, srv, "GET", "/sprints?project=infra", nil, 200))
	for _, w := range []string{`<svg class="burndown"`, "Goal: цель", "Complete sprint", "New sprint", "committed 3 SP"} {
		if !strings.Contains(page, w) {
			t.Fatalf("страница спринтов: нет %q", w)
		}
	}
	page = string(call(t, srv, "GET", "/?project=infra&sprint=active", nil, 200))
	if !strings.Contains(page, "sprint-head") || !strings.Contains(page, `data-drop-status="ready"`) || !strings.Contains(page, ">INF-2<") {
		t.Fatal("доска спринта: нет шапки, колонки бэклога или задачи")
	}

	body := call(t, srv, "POST", "/api/sprints/"+store.Itoa(sp.ID)+"/complete", map[string]any{"author": "владелец"}, 409)
	if !strings.Contains(string(body), `"count":2`) {
		t.Fatalf("завершение без выбора: %s", body)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "complete_sprint", "arguments": map[string]any{
		"sprint": store.Itoa(sp.ID), "move_unfinished_to": "backlog", "author": "claude-test"}}))
	if isErr || !strings.Contains(txt, `"state": "closed"`) {
		t.Fatalf("complete_sprint: %s", txt)
	}
	var got struct {
		Sprint   store.Sprint
		Burndown []store.BurnDay
	}
	json.Unmarshal(call(t, srv, "GET", "/api/sprints/"+store.Itoa(sp.ID), nil, 200), &got)
	if got.Sprint.State != "closed" || len(got.Burndown) == 0 {
		t.Fatalf("GET спринта: %+v", got)
	}
}
