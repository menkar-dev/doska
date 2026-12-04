package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommentEditDeleteRules(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id := mk(t, s, "x", func(n *NewTask) { n.Author = owner })
	mine, _ := s.Comment(ctx, id, "claude-a", "первый вариант")
	owners, _ := s.Comment(ctx, id, owner, "слово владельца")
	var event int64
	s.db.QueryRow(`SELECT id FROM entries WHERE task_id = ? AND kind = 'event' LIMIT 1`, id).Scan(&event)

	// По токену: своё — да; чужое и владельца — 403; событие — 400.
	if _, err := s.EditComment(ctx, mine.ID, "claude-b", "чужое", false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("чужое: %v", err)
	}
	if _, err := s.EditComment(ctx, owners.ID, "claude-a", "подмена", false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("владельца: %v", err)
	}
	if _, err := s.EditComment(ctx, event, owner, "переписать историю", true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("событие: %v", err)
	}
	other := mk(t, s, "другая")
	s.Comment(ctx, other, "claude-z", "я есть на доске") // упоминают только известных
	e, err := s.EditComment(ctx, mine.ID, "claude-a", "второй вариант, @claude-z", false)
	must(t, err)
	if e.Text != "второй вариант, @claude-z" || e.EditedAt == "" || e.Revisions != 1 {
		t.Fatalf("правка: %+v", e)
	}
	if ns := inbox(t, s, "claude-z"); len(ns) != 1 || ns[0].Kind != "mention" {
		t.Fatalf("новое упоминание при правке: %+v", ns)
	}
	// Владелец: чужое править нельзя, удалить — можно.
	if _, err := s.EditComment(ctx, mine.ID, owner, "владелец правит", true); !errors.Is(err, ErrForbidden) {
		t.Fatalf("владелец правит чужое: %v", err)
	}
	must(t, s.DeleteComment(ctx, mine.ID, owner, true))
	if err := s.DeleteComment(ctx, mine.ID, owner, true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("повторное удаление: %v", err)
	}
	if ns := inbox(t, s, "claude-z"); len(ns) != 0 {
		t.Fatal("уведомление об удалённом осталось")
	}
	d := mustDetail(t, s, id)
	var got *Entry
	for i := range d.Log {
		if d.Log[i].ID == mine.ID {
			got = &d.Log[i]
		}
	}
	if got == nil || got.Text != "" || got.DeletedBy != owner || len(got.History) != 2 ||
		got.History[0].Text != "первый вариант" || got.History[1].Action != "delete" || !strings.Contains(got.History[1].Text, "второй") {
		t.Fatalf("удалённый в журнале: %+v", got)
	}
	// База сама не даёт переписать событие.
	if _, err := s.db.Exec(`UPDATE entries SET text = 'x' WHERE id = ?`, event); err == nil {
		t.Fatal("событие переписано мимо кода")
	}
	// Архивный проект: свои комментарии править можно (комментировать — можно).
	aid := mk(t, s, "a", func(n *NewTask) { n.Project = "infra" })
	c, _ := s.Comment(ctx, aid, "claude-a", "в архиве")
	must(t, errOnly(s.ArchiveProject(ctx, "infra", true, "test")))
	if _, err := s.EditComment(ctx, c.ID, "claude-a", "в архиве, исправлено", false); err != nil {
		t.Fatalf("правка в архиве: %v", err)
	}
	if _, err := s.EditComment(ctx, c.ID, "claude-a", "  ", false); !errors.Is(err, ErrInvalid) {
		t.Fatal("пустой текст")
	}
}

func TestCommentsOverHTTP(t *testing.T) {
	srv, st := newSecureServer(t)
	id := mk(t, st, "<i>x</i>", func(n *NewTask) { n.Author = owner })
	ctx := context.Background()
	agent, _ := st.Comment(ctx, id, "claude-a", "агент")
	own, _ := st.Comment(ctx, id, owner, "владелец <script>alert(1)</script>")
	tok, js := bearer(testToken), header("Content-Type", "application/json")
	if resp, _ := do(t, "PATCH", fmt.Sprintf("%s/api/comments/%d", srv.URL, own.ID), `{"author":"claude-a","text":"x"}`, tok, js); resp.StatusCode != 403 {
		t.Fatalf("правка владельца по токену: %d", resp.StatusCode)
	}
	if resp, _ := do(t, "DELETE", fmt.Sprintf("%s/api/comments/%d?author=claude-b", srv.URL, agent.ID), "", tok); resp.StatusCode != 403 {
		t.Fatalf("удаление чужого по токену: %d", resp.StatusCode)
	}
	if resp, out := do(t, "PATCH", fmt.Sprintf("%s/api/comments/%d", srv.URL, agent.ID), `{"author":"claude-a","text":"агент, исправлено"}`, tok, js); resp.StatusCode != 200 {
		t.Fatalf("своя правка по токену: %d %s", resp.StatusCode, out)
	}
	// Владелец по cookie удаляет чужое.
	ck := login(t, srv)
	org := header("Origin", srv.URL)
	if resp, out := do(t, "DELETE", fmt.Sprintf("%s/api/comments/%d?author=владелец", srv.URL, agent.ID), "", withCk(ck), org); resp.StatusCode != 200 {
		t.Fatalf("владелец удаляет чужое: %d %s", resp.StatusCode, out)
	}
	resp, out := do(t, "GET", fmt.Sprintf("%s/api/comments/%d/history", srv.URL, agent.ID), "", tok)
	var h struct {
		Entry     Entry
		Revisions []Revision
	}
	json.Unmarshal([]byte(out), &h)
	if resp.StatusCode != 200 || len(h.Revisions) != 2 || h.Entry.DeletedAt == "" {
		t.Fatalf("история: %d %s", resp.StatusCode, out)
	}
	// Страница задачи: пометка, история, кнопки, экранирование.
	_, page := do(t, "GET", fmt.Sprintf("%s/browse/%d", srv.URL, id), "", withCk(ck))
	for _, want := range []string{"Comment deleted", "history: 2", `data-comment-edit="` + fmt.Sprint(own.ID), "&lt;script&gt;"} {
		if !strings.Contains(page, want) {
			t.Fatalf("страница задачи: нет %q", want)
		}
	}
	if strings.Contains(page, "<script>alert") || strings.Contains(page, `data-comment-edit="`+fmt.Sprint(agent.ID)) {
		t.Fatal("страница задачи: скрипт или кнопка правки чужого")
	}
	// Лента: удалённый текст не показывается, архивные проекты — только явно.
	_, out = do(t, "GET", srv.URL+"/api/activity?kind=comment", "", tok)
	if strings.Contains(out, "исправлено") || !strings.Contains(out, "deleted_at") {
		t.Fatalf("лента: %s", out)
	}
	_, page = do(t, "GET", srv.URL+"/activity", "", withCk(ck))
	if !strings.Contains(page, "&lt;i&gt;x&lt;/i&gt;") || strings.Contains(page, "<i>x</i>") {
		t.Fatal("лента: экранирование заголовка")
	}
}

func TestActivityFeedFilters(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	must(t, errOnly(s.CreateProject(ctx, ProjectInput{Key: "web", Author: "test"})))
	a := mk(t, s, "a", func(n *NewTask) { n.Project = "infra" })
	b := mk(t, s, "b", func(n *NewTask) { n.Project = "web" })
	for i := 0; i < 5; i++ {
		s.Comment(ctx, a, "claude-a", fmt.Sprint("a", i))
		s.Comment(ctx, b, "claude-b", fmt.Sprint("b", i))
	}
	items, more, err := s.Activity(ctx, ActivityFilter{Project: "infra", Kind: "comment", Limit: 3})
	must(t, err)
	if len(items) != 3 || !more || items[0].Text != "a4" || items[0].TaskKey == "" {
		t.Fatalf("первая страница: %d %v %+v", len(items), more, items[0])
	}
	next, more, _ := s.Activity(ctx, ActivityFilter{Project: "infra", Kind: "comment", Limit: 3, Before: items[2].ID})
	if len(next) != 2 || more || next[1].Text != "a0" {
		t.Fatalf("вторая страница: %d %v", len(next), more)
	}
	byB, _, _ := s.Activity(ctx, ActivityFilter{Author: "claude-b", Limit: 50})
	if len(byB) != 5 {
		t.Fatalf("по автору: %d", len(byB))
	}
	must(t, errOnly(s.ArchiveProject(ctx, "web", true, "test")))
	all, _, _ := s.Activity(ctx, ActivityFilter{Kind: "comment", Limit: 50})
	if len(all) != 5 {
		t.Fatalf("архивный проект в общей ленте: %d", len(all))
	}
	if web, _, _ := s.Activity(ctx, ActivityFilter{Project: "web", Kind: "comment"}); len(web) != 5 {
		t.Fatalf("архивный проект по имени: %d", len(web))
	}
	if _, _, err := s.Activity(ctx, ActivityFilter{Kind: "x"}); !errors.Is(err, ErrInvalid) {
		t.Fatal("kind=x")
	}
	if _, _, err := s.Activity(ctx, ActivityFilter{Project: "nope"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("неизвестный проект: %v", err)
	}
}

func TestCommentsOverMCP(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "x", "author": owner, "project": "infra"}, 201)
	var e Entry
	json.Unmarshal(call(t, srv, "POST", "/api/tasks/1/comments", map[string]any{"author": "claude-m", "text": "v1"}, 201), &e)
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "edit_comment", "arguments": map[string]any{"author": "claude-m", "id": e.ID, "text": "v2"}}))
	if isErr || !strings.Contains(txt, `"revisions": 1`) {
		t.Fatalf("edit_comment: %s", txt)
	}
	if _, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "delete_comment", "arguments": map[string]any{"author": "claude-x", "id": e.ID}})); !isErr {
		t.Fatal("delete_comment чужого")
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "comment_history", "arguments": map[string]any{"id": e.ID}}))
	if isErr || !strings.Contains(txt, `"text": "v1"`) {
		t.Fatalf("comment_history: %s", txt)
	}
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "project_activity", "arguments": map[string]any{"project": "infra", "limit": 1}}))
	if isErr || !strings.Contains(txt, `"next_before"`) || !strings.Contains(txt, "v2") {
		t.Fatalf("project_activity: %s", txt)
	}
}

func TestMigration17EntryHistory(t *testing.T) {
	skipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v16.db")
	db := migrateTo(t, path, 16)
	db.Close()
	s, err := openFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v16 → v17: %v", err)
	}
	defer s.Close()
	if snaps, _ := filepath.Glob(filepath.Join(dir, "backups", "premigration-schema-v16-*.db")); len(snaps) != 1 {
		t.Fatalf("снимок: %v", snaps)
	}
}

// DOSKA-35: пустой и пробельный комментарий — 400 с понятным английским текстом и по REST, и по MCP.
func TestEmptyCommentRefusedDOSKA35(t *testing.T) {
	srv := newTestServer(t)
	var tk Task
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "T", "project": "infra", "author": "o"}, 201), &tk)
	for _, text := range []string{"", "   ", "\n\t "} {
		out := call(t, srv, "POST", "/api/tasks/"+fmt.Sprint(tk.ID)+"/comments", map[string]any{"author": "o", "text": text}, 400)
		if !strings.Contains(string(out), "comment is empty") {
			t.Fatalf("REST %q: %s", text, out)
		}
		res := mcpCall(t, srv, "tools/call", map[string]any{"name": "add_comment", "arguments": map[string]any{"id": tk.ID, "author": "o", "text": text}})
		msg, isErr := toolText(t, res)
		if !isErr || !strings.Contains(msg, "comment is empty") {
			t.Fatalf("MCP %q: err=%v %s", text, isErr, msg)
		}
	}
	call(t, srv, "POST", "/api/tasks/"+fmt.Sprint(tk.ID)+"/comments", map[string]any{"author": "o", "text": "ok"}, 201)
}
