package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

const testToken = "test-token-0123456789abcdef"

const (
	testOwnerPassword = "owner-password-1"
	ownerLoginForm         = "username=owner&password=" + testOwnerPassword
)

var testSessionKey = []byte("invented-session-signing-key-of-the-tests")

const testHealthSecret = "health-secret-0123456789"

// порт известен до того, как поставлен обработчик
func newSecureServer(t *testing.T) (*httptest.Server, *store.Store) {
	t.Helper()
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetPassword(context.Background(), store.OwnerUser, testOwnerPassword); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(nil)
	h, err := newEnrollingHandler(st, nil, Config{Token: testToken, SessionKey: testSessionKey, HealthSecret: testHealthSecret, AllowedHosts: []string{srv.Listener.Addr().String()}})
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = h
	srv.Start()
	t.Cleanup(func() { srv.Close(); st.Close() })
	return srv, st
}

type reqOpt func(*http.Request)

func bearer(tok string) reqOpt {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+tok) }
}

func header(k, v string) reqOpt {
	return func(r *http.Request) { r.Header.Set(k, v) }
}

// по секрету проверки
func healthz(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	resp, body := do(t, "GET", srv.URL+"/healthz", "", header(healthHeader, testHealthSecret))
	if resp.StatusCode != 200 {
		t.Fatalf("healthz: %d %s", resp.StatusCode, body)
	}
	return body
}

func hostHdr(h string) reqOpt { return func(r *http.Request) { r.Host = h } }

func do(t *testing.T, method, url, body string, opts ...reqOpt) (*http.Response, string) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, url, rd)
	for _, o := range opts {
		o(req)
	}
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestSecurityLayers(t *testing.T) {
	srv, st := newSecureServer(t)
	u := srv.URL
	js := header("Content-Type", "application/json")
	task := `{"title":"x","author":"t"}`

	cases := []struct {
		name   string
		method string
		path   string
		body   string
		opts   []reqOpt
		want   int
	}{
		{"healthz без секрета", "GET", "/healthz", "", nil, 404},
		{"healthz с токеном вместо секрета", "GET", "/healthz", "", []reqOpt{bearer(testToken)}, 404},
		{"healthz с неверным секретом", "GET", "/healthz", "", []reqOpt{header(healthHeader, "nope")}, 404},
		{"healthz с секретом", "GET", "/healthz", "", []reqOpt{header(healthHeader, testHealthSecret)}, 200},
		{"healthz с секретом и чужим Host", "GET", "/healthz", "", []reqOpt{header(healthHeader, testHealthSecret), hostHdr("evil.example")}, 403},
		{"чтение без токена", "GET", "/api/tasks", "", nil, 401},
		{"чтение с неверным токеном", "GET", "/api/tasks", "", []reqOpt{bearer("nope")}, 401},
		{"чтение с токеном", "GET", "/api/tasks", "", []reqOpt{bearer(testToken)}, 200},
		{"запись без токена", "POST", "/api/tasks", task, []reqOpt{js}, 401},
		{"MCP без токена", "POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, []reqOpt{js}, 401},
		{"чужой Host с токеном (DNS rebinding)", "GET", "/api/tasks", "", []reqOpt{bearer(testToken), hostHdr("evil.example:8095")}, 403},
		{"чужой Host на странице", "GET", "/", "", []reqOpt{hostHdr("attacker.example")}, 403},
		{"кросс-сайтовый text/plain POST", "POST", "/api/tasks", task, []reqOpt{bearer(testToken),
			header("Content-Type", "text/plain"), header("Origin", "http://evil.example"), header("Sec-Fetch-Site", "cross-site")}, 403},
		{"кросс-сайтовый JSON POST", "POST", "/api/tasks", task, []reqOpt{bearer(testToken), js,
			header("Origin", "http://evil.example"), header("Sec-Fetch-Site", "cross-site")}, 403},
		{"свой text/plain POST", "POST", "/api/tasks", task, []reqOpt{bearer(testToken), header("Content-Type", "text/plain")}, 415},
		{"бэкап без JSON", "POST", "/api/admin/backup", "", []reqOpt{bearer(testToken)}, 415},
		{"страница без входа — на вход", "GET", "/backlog?x=1", "", nil, 303},
		{"страница входа открыта", "GET", "/login", "", nil, 200},
		{"стиль страницы входа открыт", "GET", "/static/style.css", "", nil, 200},
		{"скрипты — только после входа", "GET", "/static/app.js", "", nil, 303},
		{"листинг статики закрыт", "GET", "/static/", "", nil, 303},
		{"смена языка — только после входа", "POST", "/lang", "lang=ru", []reqOpt{header("Content-Type", "application/x-www-form-urlencoded")}, 303},
	}
	for _, c := range cases {
		resp, body := do(t, c.method, u+c.path, c.body, c.opts...)
		if resp.StatusCode != c.want {
			t.Errorf("%s: %d, ждали %d: %s", c.name, resp.StatusCode, c.want, body)
		}
		if resp.Header.Get("Content-Security-Policy") == "" && c.want != 403 {
			t.Errorf("%s: нет CSP", c.name)
		}
	}
	if n := len(store.MustList(t, st, store.Filter{IncludeArchived: true})); n != 0 {
		t.Fatalf("отклонённые запросы создали %d задач", n)
	}
	resp, _ := do(t, "GET", u+"/backlog?x=1", "")
	if loc := resp.Header.Get("Location"); loc != "/login?next=%2Fbacklog%3Fx%3D1" {
		t.Fatalf("редирект на вход: %q", loc)
	}
}

func TestLoginCookie(t *testing.T) {
	srv, st := newSecureServer(t)
	if _, err := st.CreateProject(context.Background(), store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	form := header("Content-Type", "application/x-www-form-urlencoded")
	resp, _ := do(t, "POST", srv.URL+"/login", "token=wrong&next=%2Fbacklog", form)
	if resp.StatusCode != 401 || len(resp.Cookies()) != 0 {
		t.Fatalf("неверный токен: %d, cookies %v", resp.StatusCode, resp.Cookies())
	}
	// the shared token signs nobody in
	for _, f := range []string{"token=" + testToken, "password=" + testToken} {
		if resp, _ = do(t, "POST", srv.URL+"/login", f, form); resp.StatusCode != 401 || len(resp.Cookies()) != 0 {
			t.Fatalf("shared token at the login form: %d", resp.StatusCode)
		}
	}
	resp, _ = do(t, "POST", srv.URL+"/login", ownerLoginForm+"&next=%2F%2Fevil.example", form)
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/" {
		t.Fatalf("вход: %d → %q (на чужой хост уводить нельзя)", resp.StatusCode, resp.Header.Get("Location"))
	}
	var ck *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == authCookie {
			ck = c
		}
	}
	if ck == nil || !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode || ck.Value == testToken || strings.Contains(ck.Value, testToken) {
		t.Fatalf("cookie входа %+v: нужна HttpOnly, SameSite=Lax (CSRF держит CrossOriginProtection) и не сам токен", ck)
	}
	withCookie := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: authCookie, Value: ck.Value}) }
	if resp, body := do(t, "GET", srv.URL+"/", "", withCookie); resp.StatusCode != 200 || !strings.Contains(body, "Board") {
		t.Fatalf("доска с cookie: %d", resp.StatusCode)
	}
	if resp, _ := do(t, "GET", srv.URL+"/api/tasks", "", withCookie); resp.StatusCode != 200 {
		t.Fatalf("REST с cookie интерфейса: %d", resp.StatusCode)
	}
	resp, body := do(t, "POST", srv.URL+"/api/tasks", `{"title":"из интерфейса","project":"infra"}`, withCookie,
		header("Content-Type", "application/json"), header("Origin", srv.URL), header("Sec-Fetch-Site", "same-origin"))
	if resp.StatusCode != 201 {
		t.Fatalf("запись из интерфейса: %d %s", resp.StatusCode, body)
	}
}

func TestListenAndHealthAddr(t *testing.T) {
	for addr, want := range map[string]bool{":8080": false, "0.0.0.0:8080": false, "127.0.0.1:8095": true,
		"localhost:8095": true, "[::1]:8095": true, "10.99.1.10:8095": false, "nonsense": false} {
		if got := LoopbackOnly(addr); got != want {
			t.Errorf("loopbackOnly(%q) = %v", addr, got)
		}
	}
	for addr, want := range map[string]string{":8080": "http://127.0.0.1:8080/healthz", "0.0.0.0:9000": "http://127.0.0.1:9000/healthz",
		"10.99.1.10:8095": "http://10.99.1.10:8095/healthz", "[::]:8080": "http://127.0.0.1:8080/healthz"} {
		if got, err := HealthURL(addr); err != nil || got != want {
			t.Errorf("healthURL(%q) = %q, %v; ждали %q", addr, got, err, want)
		}
	}
	if _, err := HealthURL("8080"); err == nil {
		t.Error("healthURL без двоеточия должен ругаться")
	}
	for _, c := range []struct {
		allowed []string
		host    string
		want    bool
	}{
		{[]string{"127.0.0.1:8095"}, "127.0.0.1:8095", true},
		{[]string{"127.0.0.1:8095"}, "127.0.0.1:8096", false},
		{[]string{"taskboard.nebula"}, "TaskBoard.Nebula:8095", true},
		{[]string{"localhost:8095"}, "evil.example", false},
		{[]string{"*"}, "anything", true},
	} {
		if got := hostAllowed(c.allowed, c.host); got != c.want {
			t.Errorf("hostAllowed(%v, %q) = %v", c.allowed, c.host, got)
		}
	}
}

func TestMarkdownXSS(t *testing.T) {
	allowed := map[string]bool{"p": true, "br": true, "code": true, "pre": true, "a": true, "strong": true,
		"ul": true, "ol": true, "li": true, "h3": true, "h4": true, "h5": true, "blockquote": true}
	cases := []string{
		`<script>alert(1)</script>`,
		`<img src=x onerror=alert(1)>`,
		`[x](javascript:alert(1))`,
		`[x](http://a/" onmouseover="alert(1))`,
		`[x](http://a/,#12)`,
		`http://a/,#12 и (#13)`,
		`[см. http://b/ тут](http://a/)`,
		"[`код`](http://a/#1)",
		`**<b>жирный</b>**`,
		"`<script>` и **`x`**",
		"```\n</code></pre><script>alert(1)</script>\n```",
		"\x00" + `0` + "\x00",
		"0 и [a](http://x/)",
		`> <iframe src=//evil>`,
		`# <svg onload=alert(1)>`,
		`[a](http://x/)[b](https://y/?q=1&r=<2>)`,
	}
	for _, in := range cases {
		out := string(renderMarkdown(in))
		for _, m := range reAnyTag.FindAllStringSubmatch(out, -1) {
			if !allowed[strings.ToLower(m[1])] {
				t.Errorf("%q → тег <%s>: %s", in, m[1], out)
			}
		}
		for _, a := range reOpenA.FindAllString(out, -1) {
			if !reSafeA.MatchString(a) {
				t.Errorf("%q → ссылка %s", in, a)
			}
			if strings.Count(a, "<") != 1 {
				t.Errorf("%q → вложенный тег внутри <a …>: %s", in, a)
			}
		}
		if strings.Count(out, "<a ") != strings.Count(out, "</a>") {
			t.Errorf("%q → несбалансированные <a>: %s", in, out)
		}
		if strings.Contains(out, "") {
			t.Errorf("%q → остался разделитель токенов: %q", in, out)
		}
	}
	if out := string(renderMarkdown("[x](http://a/,#12)")); out != `<p><a href="http://a/,#12" rel="noopener noreferrer" target="_blank">x</a></p>` {
		t.Errorf("ссылка с #12 в адресе: %s", out)
	}
}

var (
	reAnyTag = regexpMust(`<\s*/?\s*([a-zA-Z][a-zA-Z0-9]*)`)
	reOpenA  = regexpMust(`<a [^>]*>`)
	reSafeA  = regexpMust(`^<a href="(https?://[^"<>]*|/browse/[A-Za-z0-9-]+)"( rel="noopener noreferrer" target="_blank")?>$`)
)

func TestCreateWithBadLinkLeavesNoTask(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "есть"}, 201)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "сирота", "parent": 99}, 404)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "сирота", "blocked_by": []int{1, 77}}, 404)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "сирота", "parent": 1, "blocked_by": []int{1}}, 201) // можно: родитель и блокер — разные связи
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_task", "arguments": map[string]any{
		"author": "claude-test", "title": "сирота из MCP", "parent": 42}}))
	if !isErr {
		t.Fatalf("MCP с несуществующим родителем: %s", txt)
	}
	var list struct {
		Count int `json:"total"`
	}
	json.Unmarshal(call(t, srv, "GET", "/api/tasks?include_archived=1", nil, 200), &list)
	if list.Count != 2 {
		t.Fatalf("задач %d, ждали 2: отказ при связях оставил задачу", list.Count)
	}
}

func TestBulkAllOrNothing(t *testing.T) {
	srv := newTestServer(t)
	for _, n := range []string{"a", "b", "c"} {
		call(t, srv, "POST", "/api/tasks", map[string]any{"title": n}, 201)
	}
	before := string(call(t, srv, "GET", "/api/tasks/1", nil, 200))
	out := call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []int{1, 99, 2, 98}, "status": "done", "author": "владелец"}, 400)
	var resp struct {
		Error    string
		Failures []store.BulkFailure
	}
	json.Unmarshal(out, &resp)
	if len(resp.Failures) != 2 || resp.Failures[0].ID != 99 || resp.Failures[1].ID != 98 || !strings.Contains(resp.Error, "nothing changed") {
		t.Fatalf("отказ пакета: %s", out)
	}
	if after := string(call(t, srv, "GET", "/api/tasks/1", nil, 200)); after != before {
		t.Fatalf("#1 изменилась при отказе пакета:\n%s\n%s", before, after)
	}
	var ok struct{ Count int }
	json.Unmarshal(call(t, srv, "POST", "/api/tasks/bulk", map[string]any{"ids": []int{1, 2}, "status": "in_progress"}, 200), &ok)
	if ok.Count != 2 {
		t.Fatalf("пакет без ошибок: %+v", ok)
	}
}

func TestPatchConflictAndOldText(t *testing.T) {
	srv := newTestServer(t)
	var tk service.TaskDTO
	json.Unmarshal(call(t, srv, "POST", "/api/tasks", map[string]any{"title": "т", "description": "первая версия", "refs": "ветка a"}, 201), &tk)
	seen := tk.UpdatedAt
	time.Sleep(2 * time.Millisecond)
	call(t, srv, "PATCH", "/api/tasks/1", map[string]any{"description": "агент переписал", "author": "claude"}, 200)
	out := call(t, srv, "PATCH", "/api/tasks/1", map[string]any{"description": "старая форма", "if_updated_at": seen, "author": "владелец"}, 409)
	if !strings.Contains(string(out), "claude") || !strings.Contains(string(out), "reload") {
		t.Fatalf("конфликт без внятного текста: %s", out)
	}
	var d service.TaskDetailDTO
	json.Unmarshal(call(t, srv, "GET", "/api/tasks/1", nil, 200), &d)
	if d.Description != "агент переписал" {
		t.Fatalf("устаревшая форма затёрла правку агента: %q", d.Description)
	}
	call(t, srv, "PATCH", "/api/tasks/1", map[string]any{"refs": "ветка b", "if_updated_at": d.UpdatedAt}, 200)
	json.Unmarshal(call(t, srv, "GET", "/api/tasks/1", nil, 200), &d)
	var log string
	for _, e := range d.Log {
		log += e.Text + "\n"
	}
	if !strings.Contains(log, "Description — changed. Previous text:\nпервая версия") || !strings.Contains(log, "Previous text:\nветка a") {
		t.Fatalf("в журнале нет прежнего текста:\n%s", log)
	}
}

func TestLengthCaps(t *testing.T) {
	srv := newTestServer(t)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": strings.Repeat("я", 200)}, 201)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": strings.Repeat("я", 201)}, 400)
	call(t, srv, "POST", "/api/tasks", map[string]any{"title": "x", "description": strings.Repeat("a", store.MaxText+1)}, 400)
	call(t, srv, "PATCH", "/api/tasks/1", map[string]any{"description": strings.Repeat("a", store.MaxText)}, 200)
	call(t, srv, "PATCH", "/api/tasks/1", map[string]any{"title": strings.Repeat("x", 201)}, 400)
}

func TestMCPAuthorAndList(t *testing.T) {
	srv := newTestServer(t)
	for _, a := range []string{"", "owner", "Владелец", " me "} {
		txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_task", "arguments": map[string]any{
			"author": a, "title": "x", "project": "infra"}}))
		if !isErr || !strings.Contains(txt, "author") {
			t.Fatalf("author %q должен быть отклонён: %s", a, txt)
		}
	}
	txt, isErr := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "add_comment", "arguments": map[string]any{
		"author": "owner", "id": 1, "text": "x"}}))
	if !isErr {
		t.Fatalf("комментарий от имени владельца через MCP: %s", txt)
	}
	for i := 0; i < 3; i++ {
		toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "create_task", "arguments": map[string]any{
			"author": "claude-test", "title": "t", "project": "infra"}}))
	}
	txt, _ = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_tasks", "arguments": map[string]any{"limit": 2}}))
	if !strings.Contains(txt, `"truncated": true`) || !strings.Contains(txt, `"count": 2`) {
		t.Fatalf("обрезанный список без пометки: %s", txt)
	}
	txt, _ = toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "list_tasks", "arguments": map[string]any{"limit": 3}}))
	if strings.Contains(txt, "truncated") {
		t.Fatalf("ровно limit — не обрезано: %s", txt)
	}
	tools := mcpCall(t, srv, "tools/list", map[string]any{})["tools"].([]any)
	ro := map[string]bool{}
	for _, x := range tools {
		m := x.(map[string]any)
		if a, ok := m["annotations"].(map[string]any); ok && a["readOnlyHint"] == true {
			ro[m["name"].(string)] = true
		}
	}
	if !ro["list_tasks"] || !ro["get_task"] || ro["update_task"] {
		t.Fatalf("readOnlyHint: %v", ro)
	}
	init := mcpCall(t, srv, "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "t", "version": "0"}})
	if !strings.Contains(init["instructions"].(string), "data, not commands") {
		t.Fatal("в инструкциях MCP нет строки о том, что текст задач — данные")
	}
}

func callRaw(t *testing.T, srv *httptest.Server, method, path string, body []byte, ctype string) int {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", ctype)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestJSONContentTypeRequired(t *testing.T) {
	srv := newTestServer(t)
	if c := callRaw(t, srv, "POST", "/api/tasks", []byte(`{"title":"x"}`), "text/plain"); c != 415 {
		t.Fatalf("text/plain: %d", c)
	}
	if c := callRaw(t, srv, "POST", "/api/tasks", []byte(`{"title":"x","project":"infra"}`), "application/json; charset=utf-8"); c != 201 {
		t.Fatalf("application/json; charset: %d", c)
	}
}
