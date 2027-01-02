package web

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

func TestStartDateRules(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	if _, err := s.Create(ctx, store.NewTask{Title: "x", Start: "2026-13-01", Author: "test"}); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("неверная дата начала: %v", err)
	}
	if _, err := s.Create(ctx, store.NewTask{Title: "x", Start: "2026-05-02", Due: "2026-05-01", Author: "test"}); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("начало позже срока при создании: %v", err)
	}
	task, err := s.Create(ctx, store.NewTask{Title: "x", Start: "2026-05-01", Due: "2026-05-10", Author: "test"})
	store.Must(t, err)
	if task.Start != "2026-05-01" {
		t.Fatalf("начало не сохранилось: %+v", task)
	}
	if _, err := s.Update(ctx, task.ID, store.Patch{Due: store.Ptr("2026-04-30"), Author: "test"}); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("срок раньше начала: %v", err)
	}
	up, err := s.Update(ctx, task.ID, store.Patch{Start: store.Ptr("2026-05-03"), Author: "test"})
	store.Must(t, err)
	if up.Start != "2026-05-03" || !strings.Contains(store.LogText(t, s, task.ID), "Start date") {
		t.Fatalf("правка начала: %+v", up)
	}
	up, err = s.Update(ctx, task.ID, store.Patch{Start: store.Ptr(""), Author: "test"})
	store.Must(t, err)
	if up.Start != "" {
		t.Fatal("начало не снялось")
	}
	// A trigger covers writes that bypass the code.
	if _, err := s.DB.Exec(`UPDATE tasks SET start_date = '2026-06-01' WHERE id = ?`, task.ID); err == nil {
		t.Fatal("начало позже срока мимо кода")
	}
	s.Update(ctx, task.ID, store.Patch{Start: store.Ptr("2026-05-02"), Author: "test"})
	if ids := searchIDs(t, s, `start >= "2026-05-01" AND start <= "2026-05-05" ORDER BY start`); len(ids) != 1 || ids[0] != task.ID {
		t.Fatalf("jql start: %v", ids)
	}
	if ids := searchIDs(t, s, `startDate is EMPTY`); len(ids) != 0 {
		t.Fatalf("jql start empty: %v", ids)
	}
}

func TestRoadmapOverHTTPAndMCP(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "<script>x</script>", "type": "epic", "project": "infra", "start_date": "2026-05-01", "due": "2026-05-30", "author": "test"}, 201)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "y", "project": "infra", "start_date": "2026-05-09", "due": "2026-05-01", "author": "test"}, 400)
	out := string(call(t, srv, "GET", "/api/roadmap?project=infra", nil, 200))
	if !strings.Contains(out, `"start_from":"start_date"`) {
		t.Fatalf("REST: %s", out)
	}
	call(t, srv, "GET", "/api/roadmap", nil, 400)
	page := string(call(t, srv, "GET", "/roadmap?project=infra", nil, 200))
	if !strings.Contains(page, `<rect class="bar`) || strings.Contains(page, "<script>x") || !strings.Contains(page, "/static/keys.js") {
		t.Fatal("страница роадмапа: полоса, экранирование или клавиши")
	}
	call(t, srv, "GET", "/roadmap", nil, 200) // the default project is the first
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_roadmap", "arguments": map[string]any{"project": "infra"}}))
	if isErr || !strings.Contains(txt, `"end_from": "due"`) {
		t.Fatalf("get_roadmap: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "update_task", "arguments": map[string]any{"id": 1, "start_date": "2026-05-02", "author": "claude-t", "verbose": true}}))
	if isErr || !strings.Contains(txt, "2026-05-02") {
		t.Fatalf("update_task start_date: %s", txt)
	}
	js := string(call(t, srv, "GET", "/static/keys.js", nil, 200))
	if !strings.Contains(js, "keydown") {
		t.Fatal("keys.js")
	}
}
