package app

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Выпуск с move_to "0" / 0 — отказ, а не разыменование nil; процесс жив.
func TestReleaseMoveToZero(t *testing.T) {
	srv := newTestServer(t)
	var v store.Version
	json.Unmarshal(call(t, srv, "POST", "/api/projects/infra/versions", map[string]any{"name": "1.0", "author": "владелец"}, 201), &v)
	call(t, srv, "POST", "/api/projects/infra/versions", map[string]any{"name": "1.1", "author": "владелец"}, 201)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "a", "project": "infra", "fix_version": "1.0", "author": "владелец"}, 201)
	for _, mv := range []any{0, "0"} {
		body := call(t, srv, "POST", "/api/versions/"+store.Itoa(v.ID)+"/release", map[string]any{"move_to": mv, "author": "владелец"}, 400)
		if !strings.Contains(string(body), "not a version") {
			t.Fatalf("move_to %v: %s", mv, body)
		}
	}
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "release_version", "arguments": map[string]any{
		"project": "infra", "version": "1.0", "move_unfinished_to": "0", "author": "claude-test"}}))
	if !isErr || !strings.Contains(txt, "not a version") {
		t.Fatalf("MCP move_unfinished_to=0: %s", txt)
	}
	// Сервер жив и версия не выпущена.
	txt, isErr = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_versions", "arguments": map[string]any{"project": "infra"}}))
	if isErr || !strings.Contains(txt, `"unreleased"`) {
		t.Fatalf("после отказа: %s", txt)
	}
}

// Паника в обработчике MCP превращается в ошибку, процесс не падает.
func TestMCPRecoversPanics(t *testing.T) {
	h := recoverMCP(func(context.Context, string, mcp.Request) (mcp.Result, error) { panic("бум") })
	res, err := h(context.Background(), "tools/call", nil)
	if res != nil || err == nil || !strings.Contains(err.Error(), "internal server error") {
		t.Fatalf("recover: %v %v", res, err)
	}
}

// Оценка и остаток ограничены сверху: бесконечность ломала бы JSON.
func TestHoursCapped(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	id := store.Mk(t, s, "a", func(n *store.NewTask) { n.Project = "infra" })
	for name, p := range map[string]store.Patch{
		"оценка +Inf":    {Hours: store.PtrF(math.Inf(1))},
		"оценка NaN":     {Hours: store.PtrF(math.NaN())},
		"оценка 20000":   {Hours: store.PtrF(20000)},
		"остаток +Inf":   {Remaining: store.PtrF(math.Inf(1))},
		"остаток 1e9":    {Remaining: store.PtrF(1e9)},
		"остаток -2":     {Remaining: store.PtrF(-2)},
		"остаток NaN":    {Remaining: store.PtrF(math.NaN())},
		"оценка 10000.1": {Hours: store.PtrF(10000.1)},
	} {
		p.Author = "test"
		if _, err := s.Update(ctx, id, p); err == nil {
			t.Errorf("%s принято", name)
		}
	}
	if _, err := s.Create(ctx, store.NewTask{Title: "б", Project: "infra", Hours: store.PtrF(math.Inf(1)), Author: "test"}); err == nil {
		t.Error("создание с оценкой +Inf")
	}
	if _, err := s.LogWork(ctx, id, store.LogWorkInput{Time: "1h", Remaining: store.PtrF(math.Inf(1)), Author: "claude-test"}); err == nil {
		t.Error("списание с остатком +Inf")
	}
	if tk, err := s.Update(ctx, id, store.Patch{Hours: store.PtrF(10000), Remaining: store.PtrF(10000), Author: "test"}); err != nil || *tk.RemainingHours != 10000 {
		t.Fatalf("потолок 10000 ч: %v", err)
	}
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "a", "project": "infra", "author": "владелец"}, 201)
	call(t, srv, "PATCH", "/api/tasks/INF-1", map[string]any{"estimate_hours": "1e400", "author": "владелец"}, 400)
	call(t, srv, "PATCH", "/api/tasks/INF-1", map[string]any{"remaining_hours": "1e400", "author": "владелец"}, 400)
	call(t, srv, "GET", "/api/tasks/INF-1", nil, 200)
}

// Чужую запись журнала работ по токену не удалить; владелец в интерфейсе — может.
func TestWorklogDeleteByAuthor(t *testing.T) {
	srv, st := newSecureServer(t)
	ctx := context.Background()
	if _, err := st.CreateProject(ctx, store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	id := store.Mk(t, st, "a", func(n *store.NewTask) { n.Project = "infra" })
	w1, err := st.LogWork(ctx, id, store.LogWorkInput{Time: "1h", Author: "claude-a"})
	if err != nil {
		t.Fatal(err)
	}
	w2, _ := st.LogWork(ctx, id, store.LogWorkInput{Time: "1h", Author: "claude-a"})
	json := header("Content-Type", "application/json")
	resp, body := do(t, "DELETE", srv.URL+"/api/worklog/"+store.Itoa(w1.ID)+"?author=claude-b", "", bearer(testToken), json)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, `logged by \"claude-a\"`) {
		t.Fatalf("чужая запись по токену: %d %s", resp.StatusCode, body)
	}
	if resp, body := do(t, "DELETE", srv.URL+"/api/worklog/"+store.Itoa(w1.ID)+"?author=claude-a", "", bearer(testToken), json); resp.StatusCode != 200 {
		t.Fatalf("своя запись по токену: %d %s", resp.StatusCode, body)
	}
	// Владелец в интерфейсе — cookie после входа.
	form := header("Content-Type", "application/x-www-form-urlencoded")
	resp, _ = do(t, "POST", srv.URL+"/login", "token="+testToken+"&next=%2F", form)
	var ck *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == authCookie {
			ck = c
		}
	}
	withCookie := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: authCookie, Value: ck.Value}) }
	resp, body = do(t, "DELETE", srv.URL+"/api/worklog/"+store.Itoa(w2.ID)+"?author="+url.QueryEscape("владелец"), "", withCookie,
		header("Origin", srv.URL), header("Sec-Fetch-Site", "same-origin"))
	if resp.StatusCode != 200 {
		t.Fatalf("владелец удаляет чужую запись: %d %s", resp.StatusCode, body)
	}
	if ws, _ := st.Worklogs(ctx, id); len(ws) != 0 {
		t.Fatalf("осталось записей: %d", len(ws))
	}
}
