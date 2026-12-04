package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func inbox(t *testing.T, s *Store, who string) []*Notification {
	t.Helper()
	ns, _, err := s.Notifications(context.Background(), NotifyFilter{Who: who, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	return ns
}

func whoWatches(t *testing.T, s *Store, id int64) []string {
	t.Helper()
	ws, err := s.Watchers(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, w := range ws {
		out = append(out, w.Who)
	}
	return out
}

func TestMentionsParse(t *testing.T) {
	got := mentions("@claude-a, глянь; и @владелец. Почта a@b.c — нет; `@code` нет;\n```\n@fenced\n```\n@claude-a снова, @owner, @x.")
	want := []string{"claude-a", owner, "x"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("упоминания: %q, ждали %q", got, want)
	}
}

func TestWatchersAndNotificationsFlow(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	// Создатель (owner) следит, исполнитель — тоже; создание будит исполнителя.
	n := NewTask{Title: "x", Author: owner, Assignee: "claude-a"}
	task, err := s.Create(ctx, n)
	must(t, err)
	id := task.ID
	if w := whoWatches(t, s, id); !reflect.DeepEqual(w, []string{owner, "claude-a"}) {
		t.Fatalf("наблюдатели после создания: %q", w)
	}
	if ns := inbox(t, s, "claude-a"); len(ns) != 1 || !strings.HasPrefix(ns[0].Text, "Создана") {
		t.Fatalf("исполнитель не разбужен созданием: %+v", ns)
	}
	if ns := inbox(t, s, owner); len(ns) != 0 {
		t.Fatalf("автора будить не надо: %+v", ns)
	}
	// Агент комментирует: владелец получает, агент — нет; комментатор следит.
	_, err = s.Comment(ctx, id, "claude-b", "готово, @владелец посмотри")
	must(t, err)
	ns := inbox(t, s, owner)
	if len(ns) != 1 || ns[0].Kind != "mention" || ns[0].EntryKind != "comment" || ns[0].Author != "claude-b" {
		t.Fatalf("упоминание владельца: %+v", ns)
	}
	if !contains(whoWatches(t, s, id), "claude-b") {
		t.Fatal("комментатор не следит")
	}
	// Переназначение: новый исполнитель следит и разбужен событием.
	_, err = s.Update(ctx, id, Patch{Assignee: ptr("claude-c"), Author: owner})
	must(t, err)
	if ns := inbox(t, s, "claude-c"); len(ns) != 1 || !strings.Contains(ns[0].Text, "Исполнитель") {
		t.Fatalf("новый исполнитель: %+v", ns)
	}
	// Упоминание в описании — только новые: правка соседнего текста не будит заново.
	// Неизвестное имя — никого: @claude-d сначала появляется на доске.
	_, err = s.Update(ctx, id, Patch{Description: ptr("спросить @claude-d"), Author: owner})
	must(t, err)
	if ns := inbox(t, s, "claude-d"); len(ns) != 0 {
		t.Fatalf("неизвестного разбудили: %+v", ns)
	}
	s.Comment(ctx, mk(t, s, "другая"), "claude-d", "привет")
	_, err = s.Update(ctx, id, Patch{Description: ptr("спросить"), Author: owner})
	must(t, err)
	_, err = s.Update(ctx, id, Patch{Description: ptr("спросить @claude-d"), Author: owner})
	must(t, err)
	_, err = s.Update(ctx, id, Patch{Description: ptr("спросить @claude-d\n\nещё абзац"), Author: owner})
	must(t, err)
	if ns := inbox(t, s, "claude-d"); len(ns) != 1 || ns[0].Kind != "mention" {
		t.Fatalf("упоминание в описании: %+v", ns)
	}
	// Отписка: больше не будит.
	_, err = s.Watch(ctx, id, "claude-a", false)
	must(t, err)
	before := len(inbox(t, s, "claude-a"))
	_, err = s.Comment(ctx, id, owner, "ещё")
	must(t, err)
	if len(inbox(t, s, "claude-a")) != before {
		t.Fatal("отписавшийся разбужен")
	}
	// Прочитано: только свои.
	unread, _ := s.Unread(ctx, "claude-b")
	if unread == 0 {
		t.Fatal("у claude-b нет непрочитанных")
	}
	other := inbox(t, s, "claude-c")[0].ID
	if n, _ := s.MarkRead(ctx, "claude-b", []int64{other}, false); n != 0 {
		t.Fatal("отметил чужое")
	}
	if n, _ := s.MarkRead(ctx, "claude-b", nil, true); n != unread {
		t.Fatalf("все свои: %d из %d", n, unread)
	}
	if u, _ := s.Unread(ctx, "claude-b"); u != 0 {
		t.Fatal("остались непрочитанные")
	}
	// Пакетная правка тоже будит (триггер, а не код пути).
	_, err = s.BulkEdit(ctx, BulkInput{IDs: []int64{id}, Priority: "P0", Author: "claude-e"})
	must(t, err)
	if ns := inbox(t, s, owner); !strings.Contains(ns[0].Text, "Приоритет") {
		t.Fatalf("пакетная правка не разбудила: %+v", ns[0])
	}
	// Архивный проект: комментарий всё равно приходит, подписаться можно.
	pid := mk(t, s, "в архиве", func(n *NewTask) { n.Project = "infra"; n.Author = owner })
	must(t, errOnly(s.ArchiveProject(ctx, "infra", true, "test")))
	_, err = s.Watch(ctx, pid, "claude-f", true)
	must(t, err)
	_, err = s.Comment(ctx, pid, "claude-g", "вопрос")
	must(t, err)
	if len(inbox(t, s, "claude-f")) != 1 {
		t.Fatal("архивный: подписчик не разбужен")
	}
	// Прочитанные старше 90 дней уходят.
	mustExec(t, s.db, `UPDATE notifications SET read_at = '2020-01-01T00:00:00.000Z' WHERE who = 'claude-b'`)
	if n, err := s.PruneNotifications(90); err != nil || n == 0 {
		t.Fatalf("уборка: %d %v", n, err)
	}
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func TestNotificationsOverRESTAndUI(t *testing.T) {
	srv := newTestServer(t)
	var task Task
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "<b>t</b>", "author": "claude-a"}, 201), &task)
	call(t, srv, "POST", fmt.Sprintf("/api/tasks/%d/comments", task.ID), map[string]any{"author": "claude-a", "text": "@владелец <img src=x onerror=alert(1)>"}, 201)
	var out struct {
		Notifications []Notification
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
	var ws struct{ Watchers []Watcher }
	json.Unmarshal(call(t, srv, "POST", fmt.Sprintf("/api/tasks/%d/watch", task.ID), map[string]any{"author": owner, "watch": true}, 200), &ws)
	if len(ws.Watchers) != 2 || ws.Watchers[0].Who != owner || ws.Watchers[1].Who != "claude-a" { // создатель следит сам
		t.Fatalf("наблюдатели: %+v", ws)
	}
	if !strings.Contains(string(call(t, srv, "GET", fmt.Sprintf("/browse/%d", task.ID), nil, 200)), "Unwatch") {
		t.Fatal("кнопка «Не следить»")
	}
	call(t, srv, "POST", "/api/notifications/read", map[string]any{"author": owner}, 400)
	call(t, srv, "POST", "/api/notifications/read", map[string]any{"author": owner, "all": true}, 200)
	if strings.Contains(string(call(t, srv, "GET", "/inbox", nil, 200)), `class="badge"`) {
		t.Fatal("значок после «все прочитаны»")
	}
	call(t, srv, "GET", "/api/tasks/999/watchers", nil, 404)
}

func TestNotificationsByBearer(t *testing.T) {
	srv, st := newSecureServer(t)
	id := mk(t, st, "x", func(n *NewTask) { n.Author = owner })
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
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "x", "author": owner}, 201)
	call(t, srv, "POST", "/api/tasks/1/comments", map[string]any{"author": "claude-m", "text": "на связи"}, 201)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "y", "author": owner, "description": "сделай, @claude-m"}, 201)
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

func TestMigration16SeedsWatchers(t *testing.T) {
	skipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v15.db")
	db := migrateTo(t, path, 15)
	mustExec(t, db, `INSERT INTO tasks(id, title, status, priority, assignee, rank, created_at, updated_at, search)
		VALUES (1, 't', 'backlog', 2, 'claude-a', 'm', '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z', 't')`)
	mustExec(t, db, `INSERT INTO entries(task_id, kind, author, text, at) VALUES (1, 'event', 'владелец', 'Создана', '2026-01-01T00:00:00.000Z'),
		(1, 'comment', 'claude-b', 'x', '2026-01-02T00:00:00.000Z'), (1, 'event', 'claude-c', 'Статус', '2026-01-03T00:00:00.000Z')`)
	db.Close()
	s, err := openFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v15 → v16: %v", err)
	}
	defer s.Close()
	if w := whoWatches(t, s, 1); !reflect.DeepEqual(w, []string{owner, "claude-a", "claude-b"}) {
		t.Fatalf("наблюдатели из истории: %q", w)
	}
	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM notifications`).Scan(&n)
	if n != 0 {
		t.Fatalf("старые записи разбудили: %d", n)
	}
}
