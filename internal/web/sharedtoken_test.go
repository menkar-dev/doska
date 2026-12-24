package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// Режимы общего токена (TASKBOARD_SHARED_TOKEN_MODE) и необязательный author в схемах MCP. Имена выдуманные.

// syncBuf — лог пишут горутины сервера, читает тест.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func captureLog(t *testing.T) *syncBuf {
	t.Helper()
	b := &syncBuf{}
	log.SetOutput(b)
	t.Cleanup(func() { log.SetOutput(io.Discard) })
	return b
}

func sharedServer(t *testing.T, mode SharedTokenMode, lim *Limiter) (*httptest.Server, *store.Store) {
	t.Helper()
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := st.CreateProject(ctx, store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPassword(ctx, store.OwnerUser, "owner-password-1"); err != nil {
		t.Fatal(err)
	}
	h, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}, Token: usersToken, SharedMode: mode, Limiter: lim})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })
	return srv, st
}

func tool(name string, args map[string]any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}}
}

func usageOf(t *testing.T, admin *sess) map[string]int64 {
	t.Helper()
	var page struct{ Items []service.LegacyUseDTO }
	if err := json.Unmarshal(admin.want(t, "GET", "/api/v1/admin/legacy-usage", nil, 200), &page); err != nil {
		t.Fatal(err)
	}
	out := map[string]int64{}
	for _, u := range page.Items {
		out[u.Author] = u.Requests
	}
	return out
}

func TestParseSharedTokenMode(t *testing.T) {
	for in, want := range map[string]SharedTokenMode{"": SharedOn, " On ": SharedOn, "warn": SharedWarn, "OFF": SharedOff} {
		if m, err := ParseSharedTokenMode(in); err != nil || m != want {
			t.Errorf("%q: %q, %v", in, m, err)
		}
	}
	if _, err := ParseSharedTokenMode("no"); err == nil {
		t.Error("опечатка в режиме принята")
	}
}

// Режим не задан: несколько агентов с одним токеном и author в теле работают как прежде — чтения и записи REST и
// MCP, каждая подпись своя, ничего лишнего в логе и учёте.
func TestSharedTokenDefaultKeepsTodaysAgents(t *testing.T) {
	logs := captureLog(t)
	srv, st := sharedServer(t, "", nil)
	admin := mustLogin(t, srv, "owner", "owner-password-1")

	var task service.TaskDTO
	code, out := asAgent(t, srv, "POST", "/api/v1/issues", map[string]any{"title": "x", "project": "infra", "author": "bot-a"})
	if code != 201 || json.Unmarshal(out, &task) != nil {
		t.Fatalf("создание: %d %s", code, out)
	}
	if code, out := asAgent(t, srv, "PATCH", "/api/v1/issues/"+task.Key, map[string]any{"priority": 1, "author": "bot-b"}); code != 200 {
		t.Fatalf("правка: %d %s", code, out)
	}
	if code, _ := asAgent(t, srv, "GET", "/api/v1/issues", nil); code != 200 {
		t.Fatalf("чтение: %d", code)
	}
	for _, c := range []map[string]any{
		tool("add_comment", map[string]any{"id": task.Key, "text": "от bot-c", "author": "bot-c"}),
		tool("update_task", map[string]any{"id": task.Key, "status": "in_progress", "assignee": "bot-b", "author": "bot-b"}),
		tool("get_task", map[string]any{"id": task.Key}),
		tool("my_notifications", map[string]any{"author": "bot-b"}),
	} {
		if code, out := mcpRaw(t, srv, usersToken, nil, c); code != 200 || strings.Contains(out, `"isError":true`) {
			t.Fatalf("MCP %v: %d %s", c["params"], code, out)
		}
	}
	if a := taskAuthors(t, st, task.ID); len(a) != 3 || !a["bot-a"] || !a["bot-b"] || !a["bot-c"] {
		t.Fatalf("подписи: %v", a)
	}
	// Без author — отказ, как раньше, а не запись без подписи.
	if code, _ := asAgent(t, srv, "PATCH", "/api/v1/issues/"+task.Key, map[string]any{"priority": 2}); code != 403 {
		t.Fatalf("REST без author: %d", code)
	}
	if u := usageOf(t, admin); len(u) != 3 || u["bot-a"] != 1 || u["bot-b"] != 3 || u["bot-c"] != 1 {
		t.Fatalf("учёт: %v", u)
	}
	if strings.Contains(logs.String(), "общий токен") {
		t.Fatalf("режим on пишет в лог: %s", logs)
	}
	if page := string(admin.want(t, "GET", "/settings/users", nil, 200)); !strings.Contains(page, `data-mode="on"`) || !strings.Contains(page, "<code>bot-c</code>") {
		t.Fatal("на странице пользователей нет режима или учёта")
	}
}

func TestSharedTokenWarn(t *testing.T) {
	logs := captureLog(t)
	srv, st := sharedServer(t, SharedWarn, nil)
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	id := store.Mk(t, st, "x", func(n *store.NewTask) { n.Project = "infra" })

	if code, _ := asAgent(t, srv, "GET", "/api/v1/issues", nil); code != 200 {
		t.Fatalf("чтение: %d", code)
	}
	if code, out := asAgent(t, srv, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"priority": 1, "author": "bot-a"}); code != 200 {
		t.Fatalf("запись: %d %s", code, out)
	}
	if _, out := mcpRaw(t, srv, usersToken, nil, comment(id, "bot-c")); strings.Contains(out, `"isError":true`) {
		t.Fatalf("MCP: %s", out)
	}
	http.Get(srv.URL + "/healthz")
	if u := usageOf(t, admin); u[service.LegacyAll] != 3 || u["bot-a"] != 1 || u["bot-c"] != 1 || len(u) != 3 {
		t.Fatalf("учёт: %v", u)
	}
	got := logs.String()
	if strings.Count(got, "общий токен (принят: true)") != 3 || !strings.Contains(got, `author "bot-a"`) ||
		!strings.Contains(got, `author "bot-c", инструменты "add_comment"`) || strings.Contains(got, usersToken) {
		t.Fatalf("лог: %s", got)
	}
	if page := string(admin.want(t, "GET", "/settings/users", nil, 200)); !strings.Contains(page, `data-mode="warn"`) ||
		!strings.Contains(page, "<code>bot-a</code>") || strings.Contains(page, service.LegacyAll) {
		t.Fatal("страница пользователей без режима warn или учёта")
	}

	// Личный токен в этом режиме не предупреждение.
	it := issueToken(t, admin, userByAuthor(t, admin, "bot-a").ID)
	if code, _ := withToken(t, srv, it.Token, "GET", "/api/v1/issues", nil); code != 200 {
		t.Fatalf("личный токен: %d", code)
	}
	if strings.Count(logs.String(), "общий токен") != 3 {
		t.Fatalf("личный токен попал в предупреждения: %s", logs)
	}
}

func TestSharedTokenOff(t *testing.T) {
	logs := captureLog(t)
	srv, st := sharedServer(t, SharedOff, NewLimiter(2, time.Hour))
	id := store.Mk(t, st, "x", func(n *store.NewTask) { n.Project = "infra" })
	admin := mustLogin(t, srv, "owner", "owner-password-1")

	// Отказов больше, чем жетонов лимитера: непереведённый агент видит подсказку, а не 429.
	for i := 0; i < 4; i++ {
		code, out := asAgent(t, srv, "GET", "/api/v1/issues", nil)
		if code != 401 || !strings.Contains(string(out), "err.auth.shared_off") || !strings.Contains(string(out), "doska -token-for") {
			t.Fatalf("REST: %d %s", code, out)
		}
	}
	if code, out := mcpRaw(t, srv, usersToken, nil, comment(id, "bot-a")); code != 401 || !strings.Contains(out, "err.auth.shared_off") {
		t.Fatalf("MCP: %d %s", code, out)
	}
	if got := logs.String(); strings.Count(got, "общий токен (принят: false)") != 5 || strings.Contains(got, usersToken) {
		t.Fatalf("лог: %s", got)
	}
	// Проверка состояния от режима общего токена не зависит.
	if resp, body := do(t, "GET", srv.URL+"/healthz", ""); resp.StatusCode != 404 {
		t.Fatalf("healthz без секрета: %d %s", resp.StatusCode, body)
	}

	// Новый агент: учётка и токен из интерфейса, дальше REST и MCP без author.
	var bot service.UserDTO
	json.Unmarshal(admin.want(t, "POST", "/api/v1/users", map[string]any{"kind": "agent", "name": "bot-new"}, 201), &bot)
	admin.want(t, "PUT", "/api/v1/projects/infra/access/members", map[string]any{"subject_kind": "user", "subject": fmt.Sprint(bot.ID), "role": "developer"}, 200)
	it := issueToken(t, admin, bot.ID)
	if code, out := withToken(t, srv, it.Token, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"priority": 1}); code != 200 {
		t.Fatalf("REST по личному токену: %d %s", code, out)
	}
	if code, out := mcpRaw(t, srv, it.Token, nil, comment(id, "")); code != 200 || strings.Contains(out, `"isError":true`) {
		t.Fatalf("MCP по личному токену: %d %s", code, out)
	}
	if page := string(admin.want(t, "GET", "/settings/users", nil, 200)); !strings.Contains(page, `data-mode="off"`) {
		t.Fatal("страница пользователей без режима off")
	}
}

// Мост «пустой логин + общий токен» (owner без пароля) при off закрыт, при on и warn открыт.
func TestSharedTokenOffClosesLoginBridge(t *testing.T) {
	for mode, want := range map[SharedTokenMode]bool{"": true, SharedWarn: true, SharedOff: false} {
		st, err := store.OpenMem(t, 7*24*time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		h, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}, Token: usersToken, SharedMode: mode})
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(h)
		if s, code := loginAs(t, srv, "", usersToken); (s != nil) != want {
			t.Errorf("режим %q: вход общим токеном %d", mode, code)
		}
		srv.Close()
		st.Close()
	}
}

// author необязателен и помечен устаревшим у каждого подписываемого инструмента; без него по общему токену — отказ.
func TestMCPAuthorOptional(t *testing.T) {
	srv, st := sharedServer(t, "", nil)
	id := store.Mk(t, st, "x", func(n *store.NewTask) { n.Project = "infra" })
	_, out := mcpRaw(t, srv, usersToken, nil, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	var list struct {
		Result struct {
			Tools []struct {
				Name        string
				InputSchema struct {
					Required   []string
					Properties map[string]struct {
						Description string
						Deprecated  bool
					}
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, tl := range list.Result.Tools {
		p, ok := tl.InputSchema.Properties["author"]
		for _, r := range tl.InputSchema.Required {
			if r == "author" {
				t.Errorf("%s: author обязателен", tl.Name)
			}
		}
		if !ok || tl.Name == "project_activity" { // там author — фильтр
			continue
		}
		n++
		if !p.Deprecated || !strings.Contains(p.Description, "deprecated") {
			t.Errorf("%s: author не помечен устаревшим: %+v", tl.Name, p)
		}
	}
	if n < 40 {
		t.Fatalf("подписываемых инструментов: %d", n)
	}
	if _, out := mcpRaw(t, srv, usersToken, nil, comment(id, "")); !strings.Contains(out, `"isError":true`) || !strings.Contains(out, "pass author") {
		t.Fatalf("общий токен без author: %s", out)
	}
	if d, _ := st.Detail(context.Background(), id); len(d.Log) != 1 {
		t.Fatalf("запись без подписи прошла: %d", len(d.Log))
	}
}
