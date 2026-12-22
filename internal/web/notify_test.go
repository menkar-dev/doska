package web

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

func TestNotificationsOverRESTAndUI(t *testing.T) {
	srv := newTestServer(t)
	var task service.TaskDTO
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "<b>t</b>", "author": "claude-a"}, 201), &task)
	call(t, srv, "POST", fmt.Sprintf("/api/tasks/%d/comments", task.ID), map[string]any{"author": "claude-a", "text": "@владелец <img src=x onerror=alert(1)>"}, 201)
	var out struct {
		Notifications []service.NotificationDTO `json:"items"`
		Unread        int
	}
	json.Unmarshal(call(t, srv, "GET", "/api/notifications?unread=1", nil, 200), &out)
	if out.Unread != 1 || len(out.Notifications) != 1 || out.Notifications[0].Kind != "mention" {
		t.Fatalf("входящие владельца: %+v", out)
	}
	page := string(call(t, srv, "GET", "/inbox", nil, 200))
	if !strings.Contains(page, `class="badge"`) || strings.Contains(page, "<img src=x") || !strings.Contains(page, "&lt;img src=x") || strings.Contains(page, "<b>t</b>") {
		t.Fatal("входящие: значок или экранирование")
	}
	// Подписка и отписка.
	var ws struct{ Watchers []service.WatcherDTO }
	json.Unmarshal(call(t, srv, "POST", fmt.Sprintf("/api/tasks/%d/watch", task.ID), map[string]any{"author": store.Owner(), "watch": true}, 200), &ws)
	if len(ws.Watchers) != 2 || ws.Watchers[0].Who != store.Owner() || ws.Watchers[1].Who != "claude-a" { // создатель следит сам
		t.Fatalf("наблюдатели: %+v", ws)
	}
	if !strings.Contains(string(call(t, srv, "GET", fmt.Sprintf("/browse/%d", task.ID), nil, 200)), "Unwatch") {
		t.Fatal("кнопка «Не следить»")
	}
	call(t, srv, "POST", "/api/notifications/read", map[string]any{"author": store.Owner()}, 400)
	call(t, srv, "POST", "/api/notifications/read", map[string]any{"author": store.Owner(), "all": true}, 200)
	if strings.Contains(string(call(t, srv, "GET", "/inbox", nil, 200)), `class="badge"`) {
		t.Fatal("значок после «все прочитаны»")
	}
	call(t, srv, "GET", "/api/tasks/999/watchers", nil, 404)
}

func TestNotificationsByBearer(t *testing.T) {
	srv, st := newSecureServer(t)
	id := store.Mk(t, st, "x", func(n *store.NewTask) { n.Author = store.Owner() })
	st.Comment(context.Background(), id, "claude-a", "@владелец")
	tok := bearer(testToken)
	// Агент не отмечает за владельца и не подписывает владельца.
	if resp, _ := do(t, "POST", srv.URL+"/api/notifications/read", `{"author":"владелец","all":true}`, tok, header("Content-Type", "application/json")); resp.StatusCode != 403 {
		t.Fatalf("прочитано за владельца по токену: %d", resp.StatusCode)
	}
	if resp, _ := do(t, "POST", fmt.Sprintf("%s/api/tasks/%d/watch", srv.URL, id), `{"author":"owner"}`, tok, header("Content-Type", "application/json")); resp.StatusCode != 403 {
		t.Fatalf("подписка владельца по токену: %d", resp.StatusCode)
	}
	if resp, out := do(t, "POST", fmt.Sprintf("%s/api/tasks/%d/watch", srv.URL, id), `{"author":"claude-z"}`, tok, header("Content-Type", "application/json")); resp.StatusCode != 200 || !strings.Contains(out, "claude-z") {
		t.Fatalf("своя подписка: %d %s", resp.StatusCode, out)
	}
}

func TestNotificationsOverMCP(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "x", "author": store.Owner()}, 201)
	call(t, srv, "POST", "/api/tasks/1/comments", map[string]any{"author": "claude-m", "text": "на связи"}, 201)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "y", "author": store.Owner(), "description": "сделай, @claude-m"}, 201)
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "my_notifications", "arguments": map[string]any{"author": "claude-m", "mark_read": true}}))
	if isErr || !strings.Contains(txt, `"kind": "mention"`) || !strings.Contains(txt, `"marked": 1`) || !strings.Contains(txt, `"unread": 0`) {
		t.Fatalf("my_notifications: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "watch_task", "arguments": map[string]any{"author": "claude-m", "task": 1}}))
	if isErr || !strings.Contains(txt, "claude-m") {
		t.Fatalf("watch_task: %s", txt)
	}
	if _, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "my_notifications", "arguments": map[string]any{"author": "владелец"}})); !isErr {
		t.Fatal("владелец через MCP")
	}
	txt, _ = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "get_task", "arguments": map[string]any{"id": 1}}))
	if !strings.Contains(txt, `"watchers": [`) {
		t.Fatalf("get_task без watchers: %.200s", txt)
	}
}
