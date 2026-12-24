package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// agentsEnv — сервер без фикстуры «агента заводит администратор» и с подменными часами; имена выдуманные.
type agentsEnv struct {
	srv   *httptest.Server
	st    *store.Store
	svc   *service.Service
	admin *sess
	mu    sync.Mutex
	now   time.Time
}

func newAgentsEnv(t *testing.T, mod ...func(*Config)) *agentsEnv {
	t.Helper()
	st, err := store.OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	e := &agentsEnv{st: st, now: time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)}
	st.Now = func() time.Time {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.now
	}
	ctx := context.Background()
	if _, err := st.CreateProject(ctx, store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPassword(ctx, store.OwnerUser, "owner-password-1"); err != nil {
		t.Fatal(err)
	}
	cfg := Config{AllowedHosts: []string{"*"}, Token: usersToken}
	for _, f := range mod {
		f(&cfg)
	}
	e.svc = service.New(st)
	h, err := NewHandler(st, e.svc, nil, cfg)
	if err != nil {
		t.Fatal(err)
	}
	e.srv = httptest.NewServer(h)
	t.Cleanup(func() { e.svc.Runs().Close(); e.srv.Close(); st.Close() })
	e.admin = mustLogin(t, e.srv, "owner", "owner-password-1")
	return e
}

func (e *agentsEnv) advance(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = e.now.Add(d)
}

func (e *agentsEnv) agent(t *testing.T, name, role string) int64 {
	t.Helper()
	var u service.UserDTO
	json.Unmarshal(e.admin.want(t, "POST", "/api/v1/users", map[string]any{"kind": "agent", "name": name, "agent_role": role}, 201), &u)
	return u.ID
}

func (e *agentsEnv) claim(t *testing.T, body map[string]any) (int, service.LeaseDTO, string) {
	t.Helper()
	code, b := asAgent(t, e.srv, "POST", "/api/v1/agents/claim", body)
	var l service.LeaseDTO
	json.Unmarshal(b, &l)
	return code, l, string(b)
}

func (e *agentsEnv) count(t *testing.T, query string, args ...any) (n int) {
	t.Helper()
	if err := e.st.DB.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *agentsEnv) users(t *testing.T) int { return e.count(t, `SELECT COUNT(*) FROM users`) }

func (e *agentsEnv) tool(t *testing.T, name string, args map[string]any) (bool, string) {
	t.Helper()
	_, out := mcpRaw(t, e.srv, usersToken, nil, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args}})
	return !strings.Contains(out, `"isError":true`), out
}

func (e *agentsEnv) task(t *testing.T) int64 {
	t.Helper()
	return store.Mk(t, e.st, "a card", func(n *store.NewTask) { n.Project = "infra" })
}

func TestClaimDistinctNamesAndExhaustion(t *testing.T) {
	e := newAgentsEnv(t)
	for i := range 3 {
		e.agent(t, fmt.Sprintf("bot-dev-%d", i+1), "dev")
	}
	e.agent(t, "bot-review-1", "review")
	users := e.users(t)
	var wg sync.WaitGroup
	got := make(chan string, 8)
	for range 8 {
		wg.Go(func() {
			code, l, body := e.claim(t, map[string]any{"role": "dev"})
			switch {
			case code == 200:
				got <- l.Name
			case code != 409 || !strings.Contains(body, "err.agents.all_busy"):
				t.Errorf("отказ: %d %s", code, body)
			}
		})
	}
	wg.Wait()
	close(got)
	var names []string
	for n := range got {
		names = append(names, n)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"bot-dev-1", "bot-dev-2", "bot-dev-3"}) {
		t.Fatalf("выданы %v", names)
	}
	ok, out := e.tool(t, "claim_agent", map[string]any{"role": "dev", "lang": "ru"})
	if ok || !strings.Contains(out, "свободных имён") || !strings.Contains(out, "bot-dev-2") {
		t.Fatalf("отказ MCP должен назвать занятых: %s", out)
	}
	if code, _, body := e.claim(t, map[string]any{"role": "design"}); code != 409 {
		t.Fatalf("роли без агентов: %d %s", code, body)
	}
	if n := e.users(t); n != users {
		t.Fatalf("пользователей стало %d вместо %d", n, users)
	}
}

func TestLeaseTermReleaseAndRetake(t *testing.T) {
	e := newAgentsEnv(t)
	e.agent(t, "bot-dev-1", "dev")
	e.agent(t, "bot-dev-2", "dev")
	id := e.task(t)
	card := fmt.Sprintf("%d", id)
	_, first, _ := e.claim(t, map[string]any{"role": "dev", "card": card})
	_, second, _ := e.claim(t, map[string]any{"role": "dev"})
	if first.Name != "bot-dev-1" || second.Name != "bot-dev-2" || first.Card == "" {
		t.Fatalf("выдачи %+v %+v", first, second)
	}

	// Запись продлевает: через 40 минут пишет первый, ещё через 40 — свободен только второй.
	e.advance(40 * time.Minute)
	if ok, out := e.tool(t, "add_comment", map[string]any{"id": id, "text": "x", "author": first.Name}); !ok {
		t.Fatal(out)
	}
	e.advance(40 * time.Minute)
	if code, l, body := e.claim(t, map[string]any{"role": "dev"}); code != 200 || l.Name != second.Name {
		t.Fatalf("после срока ждали %s: %d %s", second.Name, code, body)
	}
	if code, _, body := e.claim(t, map[string]any{"role": "dev"}); code != 409 {
		t.Fatalf("продлённое записью выдано повторно: %d %s", code, body)
	}

	// Возврат освобождает сразу, и та же карточка получает прежнее имя.
	if ok, out := e.tool(t, "release_agent", map[string]any{"name": second.Name}); !ok {
		t.Fatal(out)
	}
	if code, out := asAgent(t, e.srv, "POST", "/api/v1/agents/release", map[string]any{"name": first.Name}); code != 200 {
		t.Fatalf("возврат: %d %s", code, out)
	}
	if code, l, body := e.claim(t, map[string]any{"role": "dev", "card": card}); code != 200 || l.Name != first.Name {
		t.Fatalf("прежнее имя по карточке: %d %s", code, body)
	}

	// Срок — настройка доски.
	e.admin.want(t, "PUT", "/api/v1/agents/settings", map[string]any{"lease_minutes": 5}, 200)
	_, short, _ := e.claim(t, map[string]any{"role": "dev", "name": second.Name})
	if want := e.now.Add(5 * time.Minute).Format(store.TimeLayout); short.Until != want {
		t.Fatalf("срок %s, ждали %s", short.Until, want)
	}
}

func TestTwoAgentsOfOneMCPSession(t *testing.T) {
	e := newAgentsEnv(t)
	e.agent(t, "bot-dev-1", "dev")
	e.agent(t, "bot-dev-2", "dev")
	id := e.task(t)
	for range 2 {
		ok, out := e.tool(t, "claim_agent", map[string]any{"role": "dev"})
		if !ok {
			t.Fatal(out)
		}
	}
	for _, name := range []string{"bot-dev-1", "bot-dev-2"} {
		if ok, out := e.tool(t, "add_comment", map[string]any{"id": id, "text": "от " + name, "author": name}); !ok {
			t.Fatal(out)
		}
		if e.count(t, `SELECT COUNT(*) FROM entries WHERE author = ?`, name) != 1 {
			t.Fatalf("нет записи от %s", name)
		}
	}
}

func TestUnknownAndDisabledAuthorRefused(t *testing.T) {
	e := newAgentsEnv(t)
	off := e.agent(t, "bot-off", "")
	e.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/users/%d", off), map[string]any{"disabled": true}, 200)
	id := e.task(t)
	users, entries := e.users(t), e.count(t, `SELECT COUNT(*) FROM entries`)
	for author, key := range map[string]string{"bot-nobody": "err.agents.unknown_author", "bot-off": "err.agents.disabled"} {
		code, body := asAgent(t, e.srv, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"title": "changed", "author": author})
		if code != 403 || !strings.Contains(string(body), key) {
			t.Errorf("REST %s: %d %s", author, code, body)
		}
		for _, lang := range []string{"en", "ru"} {
			ok, out := e.tool(t, "update_task", map[string]any{"id": id, "title": "changed", "author": author, "lang": lang})
			if ok || (key == "err.agents.unknown_author" && !strings.Contains(out, "claim_agent")) {
				t.Errorf("MCP %s %s: %s", author, lang, out)
			}
		}
	}
	if e.users(t) != users || e.count(t, `SELECT COUNT(*) FROM entries`) != entries ||
		e.count(t, `SELECT COUNT(*) FROM tasks WHERE title = 'changed'`) != 0 {
		t.Fatal("отказ что-то изменил")
	}
	// Личный токен сам называет пишущего: имя ему брать незачем.
	pid := e.agent(t, "bot-own", "")
	it := issueToken(t, e.admin, pid)
	if code, body := withToken(t, e.srv, it.Token, "POST", "/api/v1/agents/claim", map[string]any{"role": "dev"}); code != 403 {
		t.Fatalf("личный токен берёт имя: %d %s", code, body)
	}
}

// Запись под истёкшим именем выдачу не оживляет: имя берёт другой.
func TestWriteDoesNotReviveExpiredLease(t *testing.T) {
	e := newAgentsEnv(t)
	e.agent(t, "bot-dev-1", "dev")
	id := e.task(t)
	_, first, _ := e.claim(t, map[string]any{"role": "dev"})
	e.advance(61 * time.Minute)
	e.comment(t, id, first.Name, "поздний отчёт")
	if code, l, body := e.claim(t, map[string]any{"role": "dev"}); code != 200 || l.Name != first.Name {
		t.Fatalf("истёкшее имя не выдано: %d %s", code, body)
	}
}

// Задачи, оставшиеся на псевдониме, не дают удалить основного.
func TestDeleteMainCountsAliasTasks(t *testing.T) {
	e := newAgentsEnv(t)
	main := e.agent(t, "bot-main", "")
	extra := e.agent(t, "bot-extra", "")
	store.Mk(t, e.st, "a card", func(n *store.NewTask) { n.Project = "infra"; n.Assignee = "bot-extra" })
	e.cleanup(t, map[string]any{"action": "merge", "into": main, "ids": []int64{extra}}, 200)
	p := e.cleanup(t, map[string]any{"action": "delete", "ids": []int64{main}, "dry_run": true}, 200)
	if p.Items[0].OpenTasks != 1 || len(p.Items[0].Blocked) != 1 {
		t.Fatalf("задача псевдонима не учтена: %+v", p.Items[0])
	}
	e.cleanup(t, map[string]any{"action": "delete", "ids": []int64{main}}, 409)
}

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// Каждый пишущий маршрут и каждый подписанный инструмент MCP отказывает неизвестному автору — по общему токену и без
// токена — и ничего не пишет.
func TestEveryWriteRefusesUnknownAuthor(t *testing.T) {
	for _, token := range []string{usersToken, ""} {
		st, err := store.OpenMem(t, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.CreateProject(context.Background(), store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
			t.Fatal(err)
		}
		store.Mk(t, st, "a card", func(n *store.NewTask) { n.Project = "infra" })
		h, err := NewHandler(st, service.New(st), nil, Config{AllowedHosts: []string{"*"}, Token: token})
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(h)
		t.Cleanup(func() { srv.Close(); st.Close() })
		state := func() (out string) {
			for _, table := range []string{"users", "entries", "tasks", "audit"} {
				var n int
				if err := st.DB.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
					t.Fatal(err)
				}
				out += fmt.Sprintf("%s=%d ", table, n)
			}
			return out
		}
		before := state()
		routes := 0
		for _, rt := range h.(interface{ appRoutes() []route }).appRoutes() {
			if rt.Method == http.MethodGet || claimPath(apiV1+rt.Path) || strings.HasPrefix(rt.Path, "/admin/") {
				continue
			}
			for _, path := range []string{apiV1 + rt.Path, apiLegacy + legacyPath(rt.Path)} {
				routes++
				req, _ := http.NewRequest(rt.Method, srv.URL+pathParam.ReplaceAllString(path, "1")+"?author=ghost-route", strings.NewReader("{}"))
				req.Header.Set("Content-Type", "application/json")
				if token != "" {
					req.Header.Set("Authorization", "Bearer "+token)
				}
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				body, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if resp.StatusCode != 403 || !strings.Contains(string(body), "err.agents.unknown_author") {
					t.Errorf("токен %t, %s %s: %d %s", token != "", rt.Method, path, resp.StatusCode, body)
				}
			}
		}
		rpc := func(method string, params any) string {
			_, out := mcpRaw(t, srv, token, nil, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
			return out
		}
		var list struct {
			Result struct {
				Tools []struct {
					Name        string `json:"name"`
					InputSchema struct {
						Properties map[string]map[string]any `json:"properties"`
						Required   []string                  `json:"required"`
					} `json:"inputSchema"`
					Annotations struct {
						ReadOnly bool `json:"readOnlyHint"`
					} `json:"annotations"`
				} `json:"tools"`
			} `json:"result"`
		}
		raw := rpc("tools/list", map[string]any{})
		if err := json.Unmarshal([]byte(raw), &list); err != nil {
			t.Fatalf("tools/list: %v %s", err, raw)
		}
		tools := 0
		for _, tool := range list.Result.Tools {
			if _, signed := tool.InputSchema.Properties["author"]; !signed || tool.Annotations.ReadOnly {
				continue
			}
			tools++
			args := map[string]any{"author": "ghost-tool"}
			for _, k := range tool.InputSchema.Required {
				args[k] = sample(tool.InputSchema.Properties[k])
			}
			out := rpc("tools/call", map[string]any{"name": tool.Name, "arguments": args})
			if !strings.Contains(out, `"isError":true`) || !strings.Contains(out, "unknown author") {
				t.Errorf("токен %t, %s: %s", token != "", tool.Name, out)
			}
		}
		if routes < 100 || tools < 30 {
			t.Fatalf("проверено подозрительно мало: маршрутов %d, инструментов %d", routes, tools)
		}
		if after := state(); after != before {
			t.Fatalf("отказы что-то записали: %s → %s", before, after)
		}
	}
}

// sample — значение, проходящее проверку схемы аргумента: до инструмента дело не доходит.
func sample(p map[string]any) any {
	if e, ok := p["enum"].([]any); ok {
		return e[0]
	}
	typ, _ := p["type"].(string)
	if list, ok := p["type"].([]any); ok {
		for _, v := range list {
			if v != "null" {
				typ, _ = v.(string)
			}
		}
	}
	switch typ {
	case "integer", "number":
		return 1
	case "boolean":
		return false
	case "array":
		return []any{}
	case "object":
		return map[string]any{}
	case "string":
		return "x"
	}
	return 1
}

// history — всё, что чистка справочника не вправе переписать.
func (e *agentsEnv) history(t *testing.T, id int64) string {
	t.Helper()
	rows, err := e.st.DB.Query(`SELECT author, kind, text FROM entries ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var a, k, x string
		if err := rows.Scan(&a, &k, &x); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(&b, a, k, x)
	}
	code, card := asAgent(t, e.srv, "GET", fmt.Sprintf("/api/v1/issues/%d?comments=50&log_kinds=all", id), nil)
	if code != 200 {
		t.Fatalf("карточка: %d %s", code, card)
	}
	b.Write(card)
	return b.String()
}

func (e *agentsEnv) cleanup(t *testing.T, body map[string]any, want int) service.CleanupDTO {
	t.Helper()
	var out service.CleanupDTO
	json.Unmarshal(e.admin.want(t, "POST", "/api/v1/agents/cleanup", body, want), &out)
	return out
}

func (e *agentsEnv) comment(t *testing.T, id int64, author, text string) {
	t.Helper()
	if ok, out := e.tool(t, "add_comment", map[string]any{"id": id, "text": text, "author": author}); !ok {
		t.Fatal(out)
	}
}

func TestMergeAndDeleteKeepHistory(t *testing.T) {
	e := newAgentsEnv(t)
	main := e.agent(t, "bot-main", "dev")
	extra := e.agent(t, "bot-extra", "")
	gone := e.agent(t, "bot-gone", "")
	busy := e.agent(t, "bot-busy", "qa")
	id := e.task(t)
	for _, a := range []string{"bot-main", "bot-extra", "bot-gone"} {
		e.comment(t, id, a, "отчёт "+a)
	}
	before := e.history(t, id)

	// Предпросмотр ничего не меняет.
	p := e.cleanup(t, map[string]any{"action": "merge", "into": main, "ids": []int64{extra}, "dry_run": true}, 200)
	if len(p.Items) != 1 || p.Items[0].Entries != 1 || p.Into != "bot-main" || e.count(t, `SELECT COUNT(*) FROM agent_profiles WHERE alias_of IS NOT NULL`) != 0 {
		t.Fatalf("предпросмотр: %+v", p)
	}
	e.cleanup(t, map[string]any{"action": "merge", "into": main, "ids": []int64{extra}}, 200)
	e.cleanup(t, map[string]any{"action": "delete", "ids": []int64{gone}}, 200)
	if after := e.history(t, id); after != before {
		t.Fatalf("история переписана:\n%s\n---\n%s", before, after)
	}
	if e.count(t, `SELECT COUNT(*) FROM audit WHERE key IN ('au.agent_merged', 'au.agent_deleted')`) != 2 {
		t.Fatal("действия не в журнале настроек")
	}

	// Запись под псевдонимом подписывается основным, под удалённым — отказ, строка не возвращается.
	e.comment(t, id, "bot-extra", "после объединения")
	if e.count(t, `SELECT COUNT(*) FROM entries WHERE author = 'bot-main' AND text = 'после объединения'`) != 1 {
		t.Fatal("псевдоним не подписан основным")
	}
	if code, body := asAgent(t, e.srv, "POST", fmt.Sprintf("/api/v1/issues/%d/comments", id), map[string]any{"author": "bot-gone", "text": "x"}); code != 403 {
		t.Fatalf("удалённый пишет: %d %s", code, body)
	}
	if e.count(t, `SELECT COUNT(*) FROM users WHERE author = 'bot-gone'`) != 0 {
		t.Fatal("удалённое имя вернулось")
	}
	// Отчёты по роли находят и старое имя псевдонима.
	ok, out := e.tool(t, "get_task", map[string]any{"id": id, "view": "review"})
	if !ok || !strings.Contains(out, "после объединения") {
		t.Fatalf("отчёт роли dev: %s", out)
	}
	code, page := asAgent(t, e.srv, "GET", fmt.Sprintf("/api/v1/issues/%d/comments?role=dev", id), nil)
	if code != 200 || !strings.Contains(string(page), "отчёт bot-extra") || strings.Contains(string(page), "отчёт bot-gone") {
		t.Fatalf("role=dev: %d %s", code, page)
	}

	// Открытая задача, действующий токен и занятое имя не дают удалить; всё или ничего.
	e.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"assignee": "bot-main"}, 200)
	p = e.cleanup(t, map[string]any{"action": "delete", "ids": []int64{main}, "dry_run": true}, 200)
	if len(p.Items[0].Blocked) != 1 || !slices.Equal(p.Items[0].Aliases, []string{"bot-extra"}) {
		t.Fatalf("открытая задача: %+v", p.Items[0])
	}
	it := issueToken(t, e.admin, busy)
	if _, l, _ := e.claim(t, map[string]any{"role": "qa"}); l.Name != "bot-busy" {
		t.Fatal(l)
	}
	p = e.cleanup(t, map[string]any{"action": "delete", "ids": []int64{busy}, "dry_run": true}, 200)
	if len(p.Items[0].Blocked) != 2 || it.Token == "" {
		t.Fatalf("токен и занятое имя: %+v", p.Items[0])
	}
	users := e.users(t)
	e.cleanup(t, map[string]any{"action": "delete", "ids": []int64{busy}}, 409)
	e.admin.want(t, "POST", fmt.Sprintf("/api/v1/users/%d/tokens", extra), map[string]any{"name": "x"}, 409)

	// Людей и владельца эти действия не касаются.
	var human service.UserDTO
	json.Unmarshal(e.admin.want(t, "POST", "/api/v1/users", map[string]any{"username": "ada", "password": "pass-word-123"}, 201), &human)
	owner := userByAuthor(t, e.admin, store.Owner())
	for _, target := range []int64{human.ID, owner.ID} {
		e.cleanup(t, map[string]any{"action": "delete", "ids": []int64{target}}, 400)
		e.cleanup(t, map[string]any{"action": "merge", "into": main, "ids": []int64{target}}, 400)
		e.cleanup(t, map[string]any{"action": "merge", "into": target, "ids": []int64{busy}}, 400)
		e.admin.want(t, "PUT", fmt.Sprintf("/api/v1/agents/%d/role", target), map[string]any{"agent_role": "dev"}, 400)
	}
	if e.users(t) != users+1 {
		t.Fatal("отказ удалил строки")
	}
	// Управление — только администратору в интерфейсе.
	for _, path := range []string{"/api/v1/agents/cleanup", "/api/v1/agents/settings"} {
		if code, body := asAgent(t, e.srv, "POST", path, map[string]any{}); code < 400 {
			t.Fatalf("%s по токену: %d %s", path, code, body)
		}
	}
}
