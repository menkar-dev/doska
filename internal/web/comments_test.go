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

func TestCommentsOverHTTP(t *testing.T) {
	srv, st := newSecureServer(t)
	id := store.Mk(t, st, "<i>x</i>", func(n *store.NewTask) { n.Author = store.Owner() })
	ctx := context.Background()
	agent, _ := st.Comment(ctx, id, "claude-a", "агент")
	own, _ := st.Comment(ctx, id, store.Owner(), "владелец <script>alert(1)</script>")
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
		Entry     service.EntryDTO
		Revisions []service.RevisionDTO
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

func TestCommentsOverMCP(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "x", "author": store.Owner(), "project": "infra"}, 201)
	var e service.EntryDTO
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

// пустой и пробельный комментарий — 400 с понятным английским текстом и по REST, и по MCP.
func TestEmptyCommentRefusedDOSKA35(t *testing.T) {
	srv := newTestServer(t)
	var tk service.TaskDTO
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
