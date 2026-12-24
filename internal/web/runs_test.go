package web

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// runsEnv — доска с включённым запуском, двумя агентами и программой запуска; имена выдуманные.
type runsEnv struct {
	*agentsEnv
	token string
}

const launchPath = "/api/v1/projects/infra/launch"

func newRunsEnv(t *testing.T, limit int, mod ...func(*Config)) *runsEnv {
	t.Helper()
	e := &runsEnv{agentsEnv: newAgentsEnv(t, mod...)}
	e.agent(t, "bot-dev-1", "dev")
	e.agent(t, "bot-dev-2", "dev")
	e.admin.want(t, "PUT", launchPath, map[string]any{"enabled": true, "limit": limit}, 200)
	e.token = e.runner(t, "laptop")
	return e
}

func (e *runsEnv) runner(t *testing.T, name string) string {
	t.Helper()
	var r service.IssuedRunnerDTO
	json.Unmarshal(e.admin.want(t, "POST", "/api/v1/projects/infra/runners", map[string]any{"name": name}, 201), &r)
	if !strings.HasPrefix(r.Token, "dsr_") {
		t.Fatalf("токен программы: %q", r.Token)
	}
	return r.Token
}

func (e *runsEnv) runs(t *testing.T) int { return e.count(t, `SELECT COUNT(*) FROM agent_runs`) }

func (e *runsEnv) state(t *testing.T, id int64) string {
	t.Helper()
	var s string
	if err := e.st.DB.QueryRow(`SELECT state FROM agent_runs WHERE id = ?`, id).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func (e *runsEnv) assign(t *testing.T, id int64, who string) {
	t.Helper()
	e.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", id), map[string]any{"assignee": who}, 200)
}

// launched — карточка с запуском, созданным кнопкой.
func (e *runsEnv) launched(t *testing.T, agent string) (task, run int64) {
	t.Helper()
	task = e.task(t)
	var d service.RunDTO
	json.Unmarshal(e.admin.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/launch", task), map[string]any{"agent": agent}, 201), &d)
	return task, d.ID
}

func (e *runsEnv) call(t *testing.T, token, method, path string, body any) (int, service.RunnerRunDTO, string) {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, out := do(t, method, e.srv.URL+path, string(b), bearer(token), header("Content-Type", "application/json"))
	var d service.RunnerRunDTO
	json.Unmarshal([]byte(out), &d)
	return resp.StatusCode, d, out
}

func (e *runsEnv) run(t *testing.T, id int64, verb string, body map[string]any) (int, service.RunnerRunDTO, string) {
	t.Helper()
	return e.call(t, e.token, "POST", fmt.Sprintf("/api/v1/runner/runs/%d/%s", id, verb), body)
}

func (e *runsEnv) must(t *testing.T, id int64, verb string, body map[string]any) service.RunnerRunDTO {
	t.Helper()
	code, d, out := e.run(t, id, verb, body)
	if code != 200 {
		t.Fatalf("%s: %d %s", verb, code, out)
	}
	return d
}

const claimA, claimB = "claim-aaaaaaaaaaaaaaaa", "claim-bbbbbbbbbbbbbbbb"

func (e *runsEnv) list(t *testing.T, token string) []service.RunnerRunDTO {
	t.Helper()
	resp, out := do(t, "GET", e.srv.URL+"/api/v1/runner/runs", "", bearer(token))
	var v struct{ Runs []service.RunnerRunDTO }
	if err := json.Unmarshal([]byte(out), &v); err != nil || resp.StatusCode != 200 {
		t.Fatalf("список запусков: %d %s", resp.StatusCode, out)
	}
	return v.Runs
}

// Исполнителя меняют десятком путей, а запускает один: правка карточки человеком в браузере.
func TestLaunchOnlyFromPersonInBrowser(t *testing.T) {
	e := newRunsEnv(t, 5, func(c *Config) { c.OwnerBearer = true })
	const bot = "bot-dev-1"
	adminBot := e.agent(t, "bot-admin", "")
	e.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/users/%d", adminBot), map[string]any{"role": "admin"}, 200)
	var tok service.IssuedTokenDTO
	json.Unmarshal(e.admin.want(t, "POST", fmt.Sprintf("/api/v1/users/%d/tokens", adminBot), map[string]any{"name": "t"}, 201), &tok)
	var mu service.UserDTO
	json.Unmarshal(e.admin.want(t, "POST", "/api/v1/users", map[string]any{"username": "mary", "password": "password-of-mary", "role": "member"}, 201), &mu)
	e.admin.want(t, "PUT", "/api/v1/projects/infra/access/members", map[string]any{"subject_kind": "user", "subject": fmt.Sprint(mu.ID), "role": "developer"}, 200)
	mary := mustLogin(t, e.srv, "mary", "password-of-mary")

	bodies := func(author string) map[string]struct {
		method, path string
		body         map[string]any
	} {
		id := func() int64 { return e.task(t) }
		one := id()
		return map[string]struct {
			method, path string
			body         map[string]any
		}{
			"правка":         {"PATCH", fmt.Sprintf("/api/v1/issues/%d", one), map[string]any{"assignee": bot, "author": author}},
			"старый адрес":   {"PATCH", fmt.Sprintf("/api/tasks/%d", id()), map[string]any{"assignee": bot, "author": author}},
			"создание":       {"POST", "/api/v1/issues", map[string]any{"title": "x", "project": "infra", "assignee": bot, "author": author}},
			"пакет":          {"POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{id()}, "assignee": bot, "author": author}},
			"команда":        {"POST", "/api/v1/command", map[string]any{"ids": []int64{id()}, "command": "for " + bot, "author": author}},
			"кнопка":         {"POST", fmt.Sprintf("/api/v1/issues/%d/launch", id()), map[string]any{"agent": bot, "author": author}},
			"настройка":      {"PUT", launchPath, map[string]any{"enabled": true, "limit": 9, "author": author}},
			"новая програма": {"POST", "/api/v1/projects/infra/runners", map[string]any{"name": "evil", "author": author}},
		}
	}
	refused := map[string]bool{"кнопка": true, "настройка": true, "новая програма": true}
	check := func(who, what string, code int, out string) {
		t.Helper()
		if refused[what] != (code == 403) || !refused[what] && code >= 300 {
			t.Errorf("%s, %s: %d %s", who, what, code, out)
		}
		if n := e.runs(t); n != 0 {
			t.Fatalf("%s, %s: запусков %d", who, what, n)
		}
	}
	for who, cred := range map[string][2]string{"общий токен": {usersToken, "bot-dev-2"}, "общий токен владельцем": {usersToken, "owner"},
		"сам агент": {usersToken, bot}, "личный токен администратора": {tok.Token, ""}} {
		for what, c := range bodies(cred[1]) {
			b, _ := json.Marshal(c.body)
			resp, out := do(t, c.method, e.srv.URL+c.path, string(b), bearer(cred[0]), header("Content-Type", "application/json"))
			check(who, what, resp.StatusCode, out)
		}
	}
	for what, c := range bodies("") {
		if code, out := mary.do(t, c.method, c.path, c.body); true {
			check("участник без прав администратора", what, code, string(out))
		}
	}
	for what, c := range bodies("") { // владелец в браузере: пакет, команда и создание тоже не запускают
		if what == "создание" || what == "пакет" || what == "команда" {
			code, out := e.admin.do(t, c.method, c.path, c.body)
			check("владелец", what, code, string(out))
		}
	}
	for tool, args := range map[string]map[string]any{
		"create_task":   {"title": "y", "project": "infra", "assignee": bot, "estimate": 1},
		"update_task":   {"id": e.task(t), "assignee": bot},
		"bulk_update":   {"ids": []int64{e.task(t)}, "assignee": bot},
		"apply_command": {"ids": []int64{e.task(t)}, "command": "for " + bot},
	} {
		args["author"] = "bot-dev-2"
		if ok, out := e.tool(t, tool, args); !ok {
			t.Errorf("%s: %s", tool, out)
		}
		check("MCP", "правка", 200, tool)
	}
	id := e.task(t)
	e.assign(t, id, bot)
	if n := e.runs(t); n != 1 {
		t.Fatalf("владелец назначил в браузере: запусков %d", n)
	}
}

// Пока у владельца нет пароля, в браузер его пускает общий токен — тот же, что у агентов.
func TestLaunchNeedsOwnerPassword(t *testing.T) {
	e := newRunsEnv(t, 1)
	if _, err := e.st.DB.Exec(`UPDATE users SET pw_hash = '' WHERE username = 'owner'`); err != nil {
		t.Fatal(err)
	}
	id := e.task(t)
	code, out := e.admin.do(t, "POST", fmt.Sprintf("/api/v1/issues/%d/launch", id), map[string]any{"agent": "bot-dev-1"})
	if code != 403 || !strings.Contains(string(out), "err.runs.owner_password") {
		t.Fatalf("без пароля владельца: %d %s", code, out)
	}
	e.assign(t, id, "bot-dev-1")
	if n := e.runs(t); n != 0 {
		t.Fatalf("запусков %d", n)
	}
	if page := string(e.admin.want(t, "GET", e.page(t, id), nil, 200)); !strings.Contains(page, "sets a password") {
		t.Error("страница не говорит о пароле")
	}
}

func TestLaunchWithoutTokenBoard(t *testing.T) {
	e := newRunsEnv(t, 1)
	h, err := NewHandler(e.st, service.New(e.st), nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	open := httptest.NewServer(h)
	defer open.Close()
	id := e.task(t)
	js := header("Content-Type", "application/json")
	if resp, out := do(t, "PATCH", fmt.Sprintf("%s/api/v1/issues/%d", open.URL, id), `{"assignee":"bot-dev-1"}`, js, header("Sec-Fetch-Site", "same-origin")); resp.StatusCode != 200 {
		t.Fatalf("правка без токена: %d %s", resp.StatusCode, out)
	}
	if resp, _ := do(t, "POST", fmt.Sprintf("%s/api/v1/issues/%d/launch", open.URL, id), `{"agent":"bot-dev-1"}`, js); resp.StatusCode != 403 {
		t.Errorf("кнопка без токена: %d", resp.StatusCode)
	}
	if resp, _ := do(t, "GET", open.URL+"/api/v1/runner/runs", "", bearer(e.token)); resp.StatusCode != 401 {
		t.Errorf("программа на доске без токена: %d", resp.StatusCode)
	}
	if n := e.runs(t); n != 0 {
		t.Fatalf("запусков %d", n)
	}
}

func TestLaunchOffByDefault(t *testing.T) {
	e := newAgentsEnv(t)
	e.agent(t, "bot-dev-1", "dev")
	id := e.task(t)
	path := fmt.Sprintf("/api/v1/issues/%d", id)
	e.admin.want(t, "PATCH", path, map[string]any{"assignee": "bot-dev-1"}, 200)
	if n := e.count(t, `SELECT COUNT(*) FROM agent_runs`); n != 0 {
		t.Fatalf("запусков %d", n)
	}
	if out := e.admin.want(t, "POST", path+"/launch", map[string]any{"agent": "bot-dev-1"}, 409); !strings.Contains(string(out), "err.runs.off") {
		t.Errorf("выключено: %s", out)
	}
	if page := string(e.admin.want(t, "GET", e.page(t, id), nil, 200)); strings.Contains(page, "data-runs") {
		t.Error("проект без запуска показывает панель запуска")
	}
}

// Токен программы открывает только свои адреса, а их не открывает больше ничего.
func TestRunnerTokenScope(t *testing.T) {
	e := newRunsEnv(t, 1)
	id := e.task(t)
	fill := strings.NewReplacer("{id}", fmt.Sprint(id), "{key}", "infra", "{run}", "1", "{to}", "1", "{token}", "1", "{type}", "blocks")
	n := 0
	h := e.srv.Config.Handler.(interface{ appRoutes() []route })
	for _, rt := range h.appRoutes() {
		for _, prefix := range []string{apiV1 + rt.Path, apiLegacy + legacyPath(rt.Path)} {
			resp, _ := do(t, rt.Method, e.srv.URL+fill.Replace(prefix), "{}", bearer(e.token), header("Content-Type", "application/json"))
			if resp.StatusCode != 401 {
				t.Errorf("%s %s с токеном программы: %d", rt.Method, prefix, resp.StatusCode)
			}
			n++
		}
	}
	if n < 100 {
		t.Fatalf("проверено адресов: %d", n)
	}
	if code, _ := mcpRaw(t, e.srv, e.token, nil, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}); code != 401 {
		t.Errorf("/mcp с токеном программы: %d", code)
	}
	for _, p := range []string{"/", "/settings", fmt.Sprintf("/tasks/%d", id), "/api/v1/runner/../issues"} {
		if resp, _ := do(t, "GET", e.srv.URL+p, "", bearer(e.token)); resp.StatusCode == 200 {
			t.Errorf("GET %s с токеном программы открылся", p)
		}
	}
	for _, p := range [][2]string{{"GET", "runs"}, {"GET", "stream"}, {"POST", "runs/1/claim"}, {"POST", "runs/1/heartbeat"}, {"POST", "runs/1/finish"}, {"POST", "runs/1/defer"}} {
		if resp, _ := do(t, p[0], e.srv.URL+runnerPrefix+p[1], "{}", bearer(usersToken), header("Content-Type", "application/json")); resp.StatusCode != 401 {
			t.Errorf("%s с общим токеном: %d", p[1], resp.StatusCode)
		}
		if code, _ := e.admin.do(t, p[0], runnerPrefix+p[1], map[string]any{}); code != 401 {
			t.Errorf("%s по cookie: %d", p[1], code)
		}
	}
}

func TestRunnerSeesOnlyItsProjects(t *testing.T) {
	e := newRunsEnv(t, 5)
	e.admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "other", "name": "Other", "prefix": "OTH"}, 201)
	var alien service.IssuedRunnerDTO
	json.Unmarshal(e.admin.want(t, "POST", "/api/v1/projects/other/runners", map[string]any{"name": "alien"}, 201), &alien)
	_, run := e.launched(t, "bot-dev-1")
	if got := e.list(t, alien.Token); len(got) != 0 {
		t.Errorf("чужая программа видит %v", got)
	}
	for _, verb := range []string{"claim", "heartbeat", "finish", "defer"} {
		body := map[string]map[string]any{"claim": {"claim": claimA}, "heartbeat": {"claim": claimA},
			"finish": {"claim": claimA, "outcome": "done"}, "defer": {"reason": "x"}}[verb]
		if code, _, out := e.call(t, alien.Token, "POST", fmt.Sprintf("/api/v1/runner/runs/%d/%s", run, verb), body); code != 404 {
			t.Errorf("чужой %s: %d %s", verb, code, out)
		}
	}
	add := fmt.Sprintf("/api/v1/projects/infra/runners/%d", alien.ID)
	e.admin.want(t, "PUT", add, map[string]any{"on": true}, 200)
	if got := e.list(t, alien.Token); len(got) != 1 {
		t.Errorf("добавленная программа видит %v", got)
	}
	e.admin.want(t, "PUT", add, map[string]any{"on": false}, 200)
	if got := e.list(t, alien.Token); len(got) != 0 {
		t.Errorf("убранная программа видит %v", got)
	}
	e.admin.want(t, "DELETE", fmt.Sprintf("/api/v1/runners/%d", alien.ID), nil, 200)
	if code, _, _ := e.call(t, alien.Token, "GET", "/api/v1/runner/runs", nil); code != 401 {
		t.Errorf("отозванный токен: %d", code)
	}
}

func TestRunLifecycle(t *testing.T) {
	e := newRunsEnv(t, 1)
	id := store.Mk(t, e.st, "secret title of the card", func(n *store.NewTask) { n.Project, n.Description = "infra", "secret text" })
	e.assign(t, id, "bot-dev-1")
	e.assign(t, id, "bot-dev-1")
	got := e.list(t, e.token)
	if len(got) != 1 || got[0].Agent != "bot-dev-1" || got[0].Role != "dev" || got[0].State != "queued" || got[0].Issue == "" || got[0].Project != "infra" {
		t.Fatalf("очередь: %+v", got)
	}
	if _, out := do(t, "GET", e.srv.URL+"/api/v1/runner/runs", "", bearer(e.token)); strings.Contains(out, "secret") {
		t.Errorf("программе ушёл текст карточки: %s", out)
	}
	run := got[0].ID
	if code, _, out := e.run(t, run, "claim", map[string]any{"claim": "short"}); code != 400 {
		t.Errorf("короткий ключ: %d %s", code, out)
	}
	d := e.must(t, run, "claim", map[string]any{"claim": claimA})
	if d.State != "claimed" || !d.Mine || d.LeaseLeft != 90 {
		t.Fatalf("взятие: %+v", d)
	}
	if d = e.must(t, run, "claim", map[string]any{"claim": claimA}); d.State != "claimed" {
		t.Fatalf("повтор взятия: %+v", d)
	}
	if code, _, out := e.run(t, run, "claim", map[string]any{"claim": claimB}); code != 409 || !strings.Contains(out, "err.runs.taken") {
		t.Errorf("второй процесс с тем же токеном: %d %s", code, out)
	}
	if code, _, out := e.run(t, run, "heartbeat", map[string]any{"claim": claimB}); code != 409 || !strings.Contains(out, "err.runs.not_yours") {
		t.Errorf("чужая отметка: %d %s", code, out)
	}
	if d = e.must(t, run, "heartbeat", map[string]any{"claim": claimA, "running": true}); d.State != "running" {
		t.Fatalf("отметка: %+v", d)
	}
	// Назначение другому идущий запуск не трогает и второго не заводит.
	e.assign(t, id, "bot-dev-2")
	if n := e.runs(t); n != 1 || e.state(t, run) != "running" {
		t.Fatalf("запусков %d, состояние %s", n, e.state(t, run))
	}
	launch := fmt.Sprintf("/api/v1/issues/%d/launch", id)
	if out := e.admin.want(t, "POST", launch, map[string]any{"agent": "bot-dev-2"}, 409); !strings.Contains(string(out), "err.runs.active") {
		t.Errorf("второй запуск: %s", out)
	}
	if d = e.must(t, run, "finish", map[string]any{"claim": claimA, "outcome": "failed", "reason": "@off exit\n code  1"}); d.State != "failed" {
		t.Fatalf("итог: %+v", d)
	}
	if d = e.must(t, run, "finish", map[string]any{"claim": claimA, "outcome": "done"}); d.State != "failed" {
		t.Errorf("повтор итога сменил его: %+v", d)
	}
	var v service.IssueRunsDTO
	json.Unmarshal(e.admin.want(t, "GET", fmt.Sprintf("/api/v1/issues/%d/runs", id), nil, 200), &v)
	if len(v.Runs) != 1 || v.Runs[0].Note != "off exit code 1" || v.Runs[0].NoteCode != "" || v.Runs[0].StartedBy != store.Owner() || v.Runs[0].EndedAt == "" {
		t.Errorf("карточка: %+v", v.Runs[0])
	}
	e.admin.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/runs/%d/retry", id, run), nil, 201)
	if n := e.runs(t); n != 2 {
		t.Errorf("после повтора запусков %d", n)
	}
	for _, key := range []string{"au.launch_on", "au.runner_created", "au.run_launched", "au.run_retried"} {
		if n := e.count(t, `SELECT COUNT(*) FROM audit WHERE key = ? AND author = ?`, key, store.Owner()); n != 1 {
			t.Errorf("журнал настроек, %s: %d", key, n)
		}
	}
}

func TestAssignReplacesQueuedRun(t *testing.T) {
	e := newRunsEnv(t, 1)
	id := e.task(t)
	e.assign(t, id, "bot-dev-1")
	e.assign(t, id, "bot-dev-2")
	if got := e.list(t, e.token); len(got) != 1 || got[0].Agent != "bot-dev-2" {
		t.Fatalf("после переназначения: %+v", got)
	}
	e.assign(t, id, "owner")
	if got := e.list(t, e.token); len(got) != 0 {
		t.Fatalf("после назначения человеку: %+v", got)
	}
	// Заблокированная и закрытая карточки назначением не запускаются.
	blocker := e.task(t)
	e.admin.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/links", id), map[string]any{"type": "blocked_by", "to": blocker}, 200)
	e.assign(t, id, "bot-dev-1")
	if got := e.list(t, e.token); len(got) != 0 {
		t.Errorf("заблокированная карточка запущена: %+v", got)
	}
	e.admin.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/launch", id), map[string]any{"role": "dev"}, 201)
}

func TestClaimRaceAndLimit(t *testing.T) {
	e := newRunsEnv(t, 2)
	second := e.runner(t, "server")
	_, run := e.launched(t, "bot-dev-1")
	var wg sync.WaitGroup
	won := make(chan int, 10)
	for i := range 10 {
		wg.Go(func() {
			tok := []string{e.token, second}[i%2]
			code, _, out := e.call(t, tok, "POST", fmt.Sprintf("/api/v1/runner/runs/%d/claim", run), map[string]any{"claim": fmt.Sprintf("claim-of-process-%d-xxxx", i)})
			switch {
			case code == 200:
				won <- i
			case code != 409 || !strings.Contains(out, "err.runs.taken"):
				t.Errorf("проигравший: %d %s", code, out)
			}
		})
	}
	wg.Wait()
	if len(won) != 1 {
		t.Fatalf("запуск взяли %d раз", len(won))
	}
}

func TestLimitAndRoleNames(t *testing.T) {
	e := newRunsEnv(t, 1)
	var ids []int64
	for range 2 {
		id := e.task(t)
		var d service.RunDTO
		json.Unmarshal(e.admin.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/launch", id), map[string]any{"role": "dev"}, 201), &d)
		ids = append(ids, d.ID)
	}
	a := e.must(t, ids[0], "claim", map[string]any{"claim": claimA})
	if got := e.list(t, e.token); len(got) != 1 || !got[0].Mine {
		t.Errorf("на пределе предлагается лишнее: %+v", got)
	}
	if code, _, out := e.run(t, ids[1], "claim", map[string]any{"claim": claimB}); code != 409 || !strings.Contains(out, "err.runs.limit") {
		t.Fatalf("сверх предела: %d %s", code, out)
	}
	e.admin.want(t, "PUT", launchPath, map[string]any{"enabled": true, "limit": 2}, 200)
	b := e.must(t, ids[1], "claim", map[string]any{"claim": claimB})
	if a.Agent == "" || b.Agent == "" || a.Agent == b.Agent {
		t.Fatalf("имена по роли: %q и %q", a.Agent, b.Agent)
	}
	if code, _, body := e.claim(t, map[string]any{"role": "dev"}); code != 409 {
		t.Errorf("занятое запуском имя выдано ещё раз: %d %s", code, body)
	}
	// Агент запуска, спросивший своё имя, получает его же; другой карточке оно занято.
	if code, l, body := e.claim(t, map[string]any{"role": "dev", "name": a.Agent, "card": a.Issue}); code != 200 || l.Name != a.Agent {
		t.Errorf("своё имя: %d %s", code, body)
	}
	if code, _, _ := e.claim(t, map[string]any{"role": "dev", "name": a.Agent, "card": b.Issue}); code != 409 {
		t.Errorf("чужая карточка: %d", code)
	}
	e.must(t, ids[0], "finish", map[string]any{"claim": claimA, "outcome": "done"})
	if code, _, body := e.claim(t, map[string]any{"role": "dev", "name": a.Agent}); code != 200 {
		t.Errorf("имя после конца запуска: %d %s", code, body)
	}
}

func TestBusyNameWaits(t *testing.T) {
	e := newRunsEnv(t, 5)
	if code, _, body := e.claim(t, map[string]any{"role": "dev", "name": "bot-dev-1"}); code != 200 {
		t.Fatal(body)
	}
	id, run := e.launched(t, "bot-dev-1")
	if code, _, out := e.run(t, run, "claim", map[string]any{"claim": claimA}); code != 409 || !strings.Contains(out, "err.runs.agent_busy") {
		t.Fatalf("занятое имя: %d %s", code, out)
	}
	if page := string(e.admin.want(t, "GET", e.page(t, id), nil, 200)); !strings.Contains(page, "working on another issue") {
		t.Error("карточка не говорит, что агент занят")
	}
	asAgent(t, e.srv, "POST", "/api/v1/agents/release", map[string]any{"name": "bot-dev-1"})
	if d := e.must(t, run, "claim", map[string]any{"claim": claimA}); d.Agent != "bot-dev-1" {
		t.Errorf("взятие освобождённого имени: %+v", d)
	}
}

func TestStopAndFinish(t *testing.T) {
	e := newRunsEnv(t, 20)
	stop := func(id, run int64, code int) {
		t.Helper()
		e.admin.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/runs/%d/stop", id, run), nil, code)
	}
	id, run := e.launched(t, "bot-dev-1")
	stop(id, run, 200)
	if s := e.state(t, run); s != "stopped" {
		t.Fatalf("ждущий после остановки: %s", s)
	}
	stop(id, run, 409)
	for outcome, want := range map[string]string{"stopped": "stopped", "failed": "stopped", "done": "done"} {
		id, run := e.launched(t, "bot-dev-1")
		e.must(t, run, "claim", map[string]any{"claim": claimA})
		stop(id, run, 200)
		stop(id, run, 200)
		if d := e.must(t, run, "heartbeat", map[string]any{"claim": claimA, "running": true}); d.State != "stopping" {
			t.Fatalf("программа не узнала об остановке: %+v", d)
		}
		if d := e.must(t, run, "finish", map[string]any{"claim": claimA, "outcome": outcome}); d.State != want {
			t.Errorf("%s после остановки: %s", outcome, d.State)
		}
	}
	// Одновременно: побеждает записанное первым, запуск всегда заканчивается.
	for i := range 8 {
		id, run := e.launched(t, "bot-dev-2")
		e.must(t, run, "claim", map[string]any{"claim": claimA})
		var wg sync.WaitGroup
		wg.Go(func() {
			code, out := e.admin.do(t, "POST", fmt.Sprintf("/api/v1/issues/%d/runs/%d/stop", id, run), nil)
			if code != 200 && code != 409 {
				t.Errorf("остановка: %d %s", code, out)
			}
		})
		wg.Go(func() { e.run(t, run, "finish", map[string]any{"claim": claimA, "outcome": "done"}) })
		wg.Wait()
		if s := e.state(t, run); s != "done" {
			t.Fatalf("гонка %d: %s", i, s)
		}
	}
}

func TestLostRun(t *testing.T) {
	e := newRunsEnv(t, 5)
	ctx := context.Background()
	id, run := e.launched(t, "bot-dev-1")
	e.must(t, run, "claim", map[string]any{"claim": claimA})
	e.must(t, run, "heartbeat", map[string]any{"claim": claimA, "running": true})
	e.advance(60 * time.Second)
	e.must(t, run, "heartbeat", map[string]any{"claim": claimA, "running": true})
	e.advance(60 * time.Second)
	e.list(t, e.token)
	if s := e.state(t, run); s != "running" {
		t.Fatalf("срок продлён, а запуск %s", s)
	}
	e.advance(31 * time.Second)

	// Доска перезапустилась: первые 90 секунд сроки не судятся.
	again := service.New(e.st)
	loop := func(s *service.Service) {
		c, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		s.Runs().Loop(c, 10*time.Millisecond)
	}
	loop(again)
	if s := e.state(t, run); s != "running" {
		t.Fatalf("сразу после перезапуска: %s", s)
	}
	e.advance(91 * time.Second)
	loop(again)
	if s := e.state(t, run); s != "lost" {
		t.Fatalf("замолчавший: %s", s)
	}
	if code, l, body := e.claim(t, map[string]any{"role": "dev", "name": "bot-dev-1"}); code != 200 {
		t.Fatalf("имя потерянного запуска не освободилось: %d %+v %s", code, l, body)
	}
	asAgent(t, e.srv, "POST", "/api/v1/agents/release", map[string]any{"name": "bot-dev-1"})
	// Программа вернулась: запуск жив, имя снова за ним.
	if d := e.must(t, run, "heartbeat", map[string]any{"claim": claimA, "running": true}); d.State != "running" {
		t.Fatalf("вернувшийся: %+v", d)
	}
	if code, _, _ := e.claim(t, map[string]any{"role": "dev", "name": "bot-dev-1"}); code != 409 {
		t.Errorf("имя вернувшегося запуска свободно: %d", code)
	}
	e.advance(91 * time.Second)
	loop(again)
	retry := fmt.Sprintf("/api/v1/issues/%d/runs/%d/retry", id, run)
	e.admin.want(t, "POST", retry, nil, 201)
	if code, _, out := e.run(t, run, "heartbeat", map[string]any{"claim": claimA, "running": true}); code != 409 || !strings.Contains(out, "err.runs.ended") {
		t.Errorf("вернулся после повтора: %d %s", code, out)
	}
	if got := e.list(t, e.token); len(got) != 1 || got[0].ID == run {
		t.Errorf("после повтора: %+v", got)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM audit WHERE key = 'au.run_stopped'`); n != 0 {
		t.Errorf("потерю записали как остановку: %d", n)
	}
}

// Срок и отметка одновременно: запуск либо жив, либо потерян, и программа узнаёт о нём правду.
func TestLeaseEndAgainstHeartbeat(t *testing.T) {
	e := newRunsEnv(t, 5)
	_, run := e.launched(t, "bot-dev-1")
	e.must(t, run, "claim", map[string]any{"claim": claimA})
	e.advance(100 * time.Second)
	for range 8 {
		e.advance(91 * time.Second)
		var wg sync.WaitGroup
		wg.Go(func() { e.list(t, e.token) })
		var beat service.RunnerRunDTO
		wg.Go(func() { _, beat, _ = e.run(t, run, "heartbeat", map[string]any{"claim": claimA, "running": true}) })
		wg.Wait()
		if s := e.state(t, run); s != "running" || beat.State != "running" {
			t.Fatalf("после отметки: %s, ответ %+v", s, beat)
		}
	}
}

func TestQueuedRunIsNotEternal(t *testing.T) {
	e := newRunsEnv(t, 5)
	note := func(run int64) string {
		var s string
		e.st.DB.QueryRow(`SELECT note FROM agent_runs WHERE id = ? AND state = 'stopped'`, run).Scan(&s)
		return s
	}
	closed, runClosed := e.launched(t, "bot-dev-1")
	moved, runMoved := e.launched(t, "bot-dev-1")
	e.admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "other", "name": "Other", "prefix": "OTH"}, 201)
	e.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", closed), map[string]any{"status": "cancelled"}, 200)
	e.admin.want(t, "PATCH", fmt.Sprintf("/api/v1/issues/%d", moved), map[string]any{"project": "other"}, 200)
	e.list(t, e.token)
	if a, b := note(runClosed), note(runMoved); a != "@closed" || b != "@moved" {
		t.Errorf("закрытая %q, переехавшая %q", a, b)
	}
	_, old := e.launched(t, "bot-dev-1")
	e.advance(24*time.Hour + time.Second)
	if got := e.list(t, e.token); len(got) != 0 || note(old) != "@expired" {
		t.Errorf("через сутки: %+v, %q", got, note(old))
	}
	_, off := e.launched(t, "bot-dev-1")
	e.admin.want(t, "PUT", launchPath, map[string]any{"enabled": false, "limit": 1}, 200)
	if got := e.list(t, e.token); len(got) != 0 || note(off) != "@off" {
		t.Errorf("после выключения: %+v, %q", got, note(off))
	}
}

func TestDefer(t *testing.T) {
	e := newRunsEnv(t, 5)
	id, run := e.launched(t, "bot-dev-1")
	e.must(t, run, "defer", map[string]any{"reason": "<b>quiet</b> hours\u202e"})
	page := string(e.admin.want(t, "GET", e.page(t, id), nil, 200))
	if !strings.Contains(page, "&lt;b&gt;quiet&lt;/b&gt; hours") || strings.Contains(page, "\u202e") {
		t.Error("причина задержки не показана или показана как есть")
	}
	e.must(t, run, "claim", map[string]any{"claim": claimA})
	if code, _, _ := e.run(t, run, "defer", map[string]any{"reason": "x"}); code != 409 {
		t.Errorf("отложить взятый: %d", code)
	}
}

type runnerEvents struct {
	resp *http.Response
	ch   chan string
}

func openStream(t *testing.T, url, token string) *runnerEvents {
	t.Helper()
	req, _ := http.NewRequest("GET", url+"/api/v1/runner/stream", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if ct := resp.Header.Get("Content-Type"); resp.StatusCode != 200 || !strings.HasPrefix(ct, "text/event-stream") || resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("поток: %d %q", resp.StatusCode, ct)
	}
	s := &runnerEvents{resp, make(chan string, 100)}
	go func() {
		defer close(s.ch)
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			if v, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
				s.ch <- v
			}
		}
	}()
	t.Cleanup(func() { resp.Body.Close() })
	return s
}

// next — ближайшее событие, кроме ping; пусто — поток закрылся.
func (s *runnerEvents) next(t *testing.T) string {
	t.Helper()
	late := time.After(5 * time.Second)
	for {
		select {
		case v := <-s.ch:
			if v != "ping" {
				return v
			}
		case <-late:
			t.Fatal("событий нет 5 с")
		}
	}
}

func (s *runnerEvents) want(t *testing.T, events ...string) {
	t.Helper()
	for _, w := range events {
		if v := s.next(t); v != w {
			t.Fatalf("событие %q, ждали %q", v, w)
		}
	}
}

// Настоящий сервер с короткими сроками: поток переживает их, будит меньше чем за секунду и закрывается с отзывом.
func TestRunnerStream(t *testing.T) {
	e := newRunsEnv(t, 5, func(c *Config) { c.runnerPing = 50 * time.Millisecond })
	srv := httptest.NewUnstartedServer(e.srv.Config.Handler)
	srv.Config.ReadTimeout, srv.Config.WriteTimeout, srv.Config.IdleTimeout = 300*time.Millisecond, 300*time.Millisecond, 300*time.Millisecond
	srv.Start()
	defer srv.Close()
	s := openStream(t, srv.URL, e.token)
	s.want(t, "hello", "wake")
	time.Sleep(time.Second)
	var set service.LaunchSettingsDTO
	json.Unmarshal(e.admin.want(t, "GET", launchPath, nil, 200), &set)
	if len(set.Runners) != 1 || !set.Runners[0].Connected {
		t.Fatalf("программа не числится подключённой: %+v", set.Runners)
	}
	id := e.task(t)
	began := time.Now()
	e.assign(t, id, "bot-dev-1")
	s.want(t, "wake")
	got := e.list(t, e.token)
	if took := time.Since(began); len(got) != 1 || took > time.Second {
		t.Fatalf("от назначения до программы %v: %+v", took, got)
	}
	e.must(t, got[0].ID, "claim", map[string]any{"claim": claimA})
	e.admin.want(t, "POST", fmt.Sprintf("/api/v1/issues/%d/runs/%d/stop", id, got[0].ID), nil, 200)
	s.want(t, "wake")

	// Молчащая программа с висящим соединением подключённой не считается.
	e.advance(2 * time.Minute)
	json.Unmarshal(e.admin.want(t, "GET", launchPath, nil, 200), &set)
	if set.Runners[0].Connected {
		t.Error("молчит две минуты, а числится подключённой")
	}
	// Пятый поток закрывает старейший.
	var more []*runnerEvents
	for range 4 {
		x := openStream(t, srv.URL, e.token)
		x.want(t, "hello", "wake")
		more = append(more, x)
	}
	for v := s.next(t); v != "bye"; v = s.next(t) {
	}
	e.admin.want(t, "DELETE", fmt.Sprintf("/api/v1/runners/%d", set.Runners[0].ID), nil, 200)
	for _, x := range more {
		x.want(t, "bye", "")
	}
}

func TestRunnerStreamEndsOnShutdown(t *testing.T) {
	e := newRunsEnv(t, 1)
	srv := httptest.NewServer(e.srv.Config.Handler)
	defer srv.Close()
	srv.Config.RegisterOnShutdown(e.svc.Runs().Close)
	s := openStream(t, srv.URL, e.token)
	s.want(t, "hello", "wake")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := srv.Config.Shutdown(ctx); err != nil {
		t.Fatalf("доска ждёт поток: %v", err)
	}
	s.want(t, "bye", "")
}

func TestRunNoteIsOneCleanLine(t *testing.T) {
	for in, want := range map[string]string{"a\n\tb": "a b", "@off": "off", " @ @busy": "busy", "x\u200b\x00y": "x y",
		strings.Repeat("я", 300): strings.Repeat("я", 200)} {
		if got := issue.CleanRunNote(in); got != want {
			t.Errorf("%q → %q, ждали %q", in, got, want)
		}
	}
}

// page — адрес страницы карточки.
func (e *agentsEnv) page(t *testing.T, id int64) string {
	t.Helper()
	k, err := e.st.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return "/browse/" + k.Key
}
