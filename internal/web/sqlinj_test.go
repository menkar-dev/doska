package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/store"
)

// Сторож SQL-инъекций: значения со спецсимволами SQL в фильтрах REST, MCP и JQL не дают 500,
// не возвращают лишних строк и находятся как есть. Идёт и на SQLite, и на Postgres (-tags pg),
// и от владельца, и от участника одного проекта (VisSQL/VisLit работают только у не-админа).
var sqlPayloads = []string{
	`'`, `''`, `--`, `;`, `"`, `\`, `%`, `_`,
	`" OR 1=1`, `' OR '1'='1`, `x') OR ('1'='1`, `'; DROP TABLE tasks; --`, `\' OR 1=1 --`, `a" OR "1"="1`,
}

// ghost — задача чужого проекта: участнику infra она не видна ни в одном ответе.
const ghostTitle = "ghost-hidden-task"

type sqlEnv struct {
	t      *testing.T
	srv    *httptest.Server
	cookie *http.Cookie
	member bool
	tagOK  map[string]bool
}

func (e sqlEnv) req(method, path string, body any) (int, []byte) {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r, _ := http.NewRequest(method, e.srv.URL+path, rd)
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(e.cookie)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	if e.member && bytes.Contains(out, []byte(ghostTitle)) {
		e.t.Fatalf("%s %s: участнику отдана задача чужого проекта: %s", method, path, out)
	}
	return resp.StatusCode, out
}

func (e sqlEnv) get(path string) (int, []byte) { e.t.Helper(); return e.req("GET", path, nil) }

// mcp вызывает инструмент по токену; ошибка базы в тексте — провал.
func (e sqlEnv) mcp(name string, args map[string]any) (string, bool) {
	e.t.Helper()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	r, _ := http.NewRequest("POST", e.srv.URL+"/mcp", bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	r.Header.Set("MCP-Protocol-Version", "2025-06-18")
	r.Header.Set("Authorization", "Bearer "+usersToken)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var env struct {
		Result map[string]any `json:"result"`
		Error  any            `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || env.Result == nil {
		e.t.Fatalf("mcp %s %v: %d %s", name, args, resp.StatusCode, raw)
	}
	txt, bad := toolText(e.t, env.Result)
	low := strings.ToLower(txt)
	for _, s := range []string{"internal server error", "sqlstate", "syntax error at", "near \"", "unrecognized token", "sql logic", "no such table"} {
		if strings.Contains(low, s) {
			e.t.Fatalf("mcp %s %v: ошибка базы наружу: %s", name, args, txt)
		}
	}
	return txt, bad
}

// rows — элементы массива коллекции из ответа REST (items) или MCP (tasks/activity).
func rows(t *testing.T, b []byte) []map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("не JSON: %v\n%s", err, b)
	}
	for _, k := range []string{"items", "tasks", "activity"} {
		if a, ok := m[k].([]any); ok {
			out := make([]map[string]any, 0, len(a))
			for _, x := range a {
				r, _ := x.(map[string]any)
				out = append(out, r)
			}
			return out
		}
	}
	return nil
}

func str(r map[string]any, k string) string { s, _ := r[k].(string); return s }

// jqlQuote — строковый литерал JQL.
func jqlQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func wantOne(ok bool) int {
	if ok {
		return 1
	}
	return 0
}

// sqlWorld поднимает доску с тремя обычными задачами, по задаче на каждое значение (заголовок, описание,
// исполнитель, метка, автор комментария) и чужим проектом hidden; member — ходить участником infra, не владельцем.
func sqlWorld(t *testing.T, member bool) sqlEnv {
	t.Helper()
	srv, st := usersServer(t, "infra", "hidden")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	e := sqlEnv{t: t, srv: srv, cookie: admin.cookie, tagOK: map[string]bool{}}
	post := func(body map[string]any) (int, []byte) { return e.req("POST", "/api/tasks", body) }
	for i := 0; i < 3; i++ {
		if code, b := post(map[string]any{"project": "infra", "title": fmt.Sprintf("обычная %d", i), "assignee": "ivan", "tags": []string{"plain"}, "create_labels": true}); code != 201 {
			t.Fatalf("сид: %d %s", code, b)
		}
	}
	if code, b := post(map[string]any{"project": "hidden", "title": ghostTitle, "assignee": "ghost"}); code != 201 {
		t.Fatalf("сид hidden: %d %s", code, b)
	}
	var lost []string
	for i, p := range sqlPayloads {
		body := map[string]any{"project": "infra", "title": fmt.Sprintf("seed%d %s", i, p), "description": "d " + p, "assignee": p, "author": p,
			"tags": []string{p}, "create_labels": true}
		code, b := post(body)
		if code == 201 {
			e.tagOK[p] = true
		} else {
			// метка со спецсимволами не прошла проверку ключа — заводим без неё
			lost = append(lost, p)
			delete(body, "tags")
			if code, b = post(body); code != 201 {
				t.Fatalf("создание %q: %d %s", p, code, b)
			}
		}
		var created struct{ ID int64 }
		_ = json.Unmarshal(b, &created)
		if code, b := e.req("POST", fmt.Sprintf("/api/tasks/%d/comments", created.ID), map[string]any{"author": p, "text": "c " + p}); code != 201 {
			t.Fatalf("комментарий %q: %d %s", p, code, b)
		}
	}
	if len(e.tagOK) == 0 {
		t.Fatal("ни одна метка со спецсимволами не принята: ветка tag проверяла бы только пустой ответ")
	}
	if len(lost) > 0 {
		t.Logf("метки не приняты (проверка ключа), для них tag ждёт 0 строк: %q", lost)
	}
	if member {
		ctx := context.Background()
		u, err := st.CreateUser(ctx, store.UserInput{Username: "alice", Password: "alice-password-1"})
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SetMember(ctx, "infra", u.ID, store.RoleEditor); err != nil {
			t.Fatal(err)
		}
		e.cookie = mustLogin(t, srv, "alice", "alice-password-1").cookie
		e.member = true
	}
	return e
}

// exact: фильтр равенства — вернуться должна ровно одна задача этого значения (want=1) либо ничего (want=0).
// При want=1 ответ обязан быть 200: молчаливый отказ фильтра не должен сходить за «значение найдено».
func (e sqlEnv) exact(what, path string, want int, field, p string) {
	e.t.Helper()
	code, b := e.get(path)
	if code >= 500 {
		e.t.Fatalf("%s %q: %d %s", what, p, code, b)
	}
	if code != 200 {
		if want > 0 {
			e.t.Fatalf("%s %q: %d вместо 200: %s", what, p, code, b)
		}
		return
	}
	rs := rows(e.t, b)
	if len(rs) != want {
		e.t.Fatalf("%s %q: строк %d, ждали %d: %s", what, p, len(rs), want, b)
	}
	for _, r := range rs {
		if field != "" && str(r, field) != p {
			e.t.Fatalf("%s %q: лишняя строка %s=%q", what, p, field, str(r, field))
		}
	}
}

func (e sqlEnv) contains(what, path, p string) {
	e.t.Helper()
	code, b := e.get(path)
	if code != 200 {
		e.t.Fatalf("%s %q: %d %s", what, p, code, b)
	}
	rs := rows(e.t, b)
	if len(rs) < 1 {
		e.t.Fatalf("%s %q не нашёл свою задачу: %s", what, p, b)
	}
	for _, r := range rs {
		if txt := strings.ToLower(str(r, "title") + str(r, "description")); !strings.Contains(txt, strings.ToLower(p)) {
			e.t.Fatalf("%s %q: лишняя строка %q", what, p, str(r, "title"))
		}
	}
}

func TestSQLInjectionGuard(t *testing.T) {
	for _, member := range []bool{false, true} {
		who := map[bool]string{false: "owner", true: "member"}[member]
		t.Run(who, func(t *testing.T) { sqlRun(t, sqlWorld(t, member)) })
	}
}

func sqlRun(t *testing.T, e sqlEnv) {
	for _, p := range sqlPayloads {
		p := p
		qp := url.QueryEscape(p)
		t.Run("rest/"+p, func(t *testing.T) {
			e.t = t
			e.exact("assignee", "/api/v1/issues?assignee="+qp, 1, "assignee", p)
			e.exact("tag", "/api/v1/issues?tag="+qp, wantOne(e.tagOK[p]), "", p)
			// Параметры, которые обязаны быть перечислением, числом или ссылкой: отказ 4xx, но не 500 и не лишние строки.
			for _, f := range []string{"project", "sprint", "fix_version", "type", "priority", "parent", "due_before", "status", "category"} {
				e.exact(f, "/api/v1/issues?"+f+"="+qp, 0, "", p)
			}
			e.exact("saved filter", "/api/v1/search?filter="+qp, 0, "", p)
			e.contains("q", "/api/v1/issues?q="+qp, p)

			e.exact("jql assignee", "/api/v1/search?jql="+url.QueryEscape("assignee = "+jqlQuote(p)), 1, "assignee", p)
			e.exact("jql project", "/api/v1/search?jql="+url.QueryEscape("project = "+jqlQuote(p)), 0, "", p)
			e.exact("jql label", "/api/v1/search?jql="+url.QueryEscape("label = "+jqlQuote(p)), wantOne(e.tagOK[p]), "", p)
			e.contains("jql text", "/api/v1/search?jql="+url.QueryEscape("text ~ "+jqlQuote(p)), p)
			if code, b := e.get("/api/v1/search?jql=" + qp); code >= 500 {
				t.Fatalf("jql=%q: %d %s", p, code, b)
			}
			// Сохранённый фильтр с вредным JQL: создание и разбор не падают.
			if code, b := e.req("POST", "/api/v1/filters", map[string]any{"name": "f " + p, "jql": "assignee = " + jqlQuote(p)}); code >= 500 {
				t.Fatalf("filter create %q: %d %s", p, code, b)
			}
			for _, path := range []string{"/api/v1/jql/suggest?q=" + qp, "/api/v1/command/suggest?q=" + qp, "/api/v1/notifications?who=" + qp,
				"/api/v1/issues/1/comments?author=" + qp + "&role=" + qp, "/api/v1/issues/1/events?author=" + qp + "&role=" + qp,
				"/api/v1/activity?kind=" + qp, "/api/v1/activity?project=" + qp} {
				if code, b := e.get(path); code >= 500 {
					t.Fatalf("%s: %d %s", path, code, b)
				}
			}
			// Команда: сухой прогон по каждому слову с вредным значением — путь cmdQuery и разбор команд.
			for _, w := range []string{"status", "sprint", "assignee", "project", "tag", "priority", "fix_version", "version", "type", "parent", "due", "estimate", "me"} {
				if code, b := e.req("POST", "/api/v1/command", map[string]any{"ids": []int{1}, "command": w + " " + jqlQuote(p), "author": "claude-test", "dry_run": true}); code >= 500 {
					t.Fatalf("command %s %q: %d %s", w, p, code, b)
				}
			}
			// Лента: автор — ровно значение; свой комментарий находится, чужие — нет.
			code, b := e.get("/api/v1/activity?author=" + qp)
			if code != 200 {
				t.Fatalf("activity author %q: %d %s", p, code, b)
			}
			rs := rows(t, b)
			if len(rs) < 1 {
				t.Fatalf("activity author %q не нашёл свой комментарий: %s", p, b)
			}
			for _, r := range rs {
				if str(r, "author") != p {
					t.Fatalf("activity author %q: лишняя строка автора %q", p, str(r, "author"))
				}
			}
			if code, b = e.get("/api/v1/activity?project=" + qp); code == 200 && len(rows(t, b)) != 0 {
				t.Fatalf("activity project %q вернула строки: %s", p, b)
			}
		})

		if e.member {
			continue // MCP ходит по токену владельца
		}
		t.Run("mcp/"+p, func(t *testing.T) {
			e.t = t
			count := func(name string, args map[string]any, want int, field string) {
				t.Helper()
				txt, bad := e.mcp(name, args)
				if bad {
					if want != 0 {
						t.Fatalf("%s %v: ошибка вместо ответа: %s", name, args, txt)
					}
					return
				}
				rs := rows(t, []byte(txt))
				if len(rs) != want && !(want < 0 && len(rs) > 0) { // want<0: «хотя бы одна»
					t.Fatalf("%s %v: строк %d, ждали %d: %s", name, args, len(rs), want, txt)
				}
				for _, r := range rs {
					if field != "" && str(r, field) != p {
						t.Fatalf("%s %v: лишняя строка %s=%q", name, args, field, str(r, field))
					}
				}
			}
			count("list_tasks", map[string]any{"assignee": p}, 1, "assignee")
			count("list_tasks", map[string]any{"tag": p}, wantOne(e.tagOK[p]), "")
			count("list_tasks", map[string]any{"project": p}, 0, "")
			count("search_tasks", map[string]any{"jql": "assignee = " + jqlQuote(p)}, 1, "assignee")
			count("search_tasks", map[string]any{"jql": "project = " + jqlQuote(p)}, 0, "")
			e.mcp("search_tasks", map[string]any{"jql": p})
			count("project_activity", map[string]any{"author": p}, -1, "author")
			count("project_activity", map[string]any{"project": p}, 0, "")
			if txt, bad := e.mcp("list_tasks", map[string]any{"q": p}); bad || len(rows(t, []byte(txt))) < 1 {
				t.Fatalf("list_tasks q %q: %v %s", p, bad, txt)
			}
			e.mcp("jql_suggest", map[string]any{"q": p})
			e.mcp("command_suggest", map[string]any{"q": p})
			e.mcp("my_notifications", map[string]any{"author": p})
			// apply_command и bulk_update идут через разбор команд и cmdQuery; dry_run ничего не пишет.
			for _, w := range []string{"status", "sprint", "assignee", "project", "tag", "priority", "fix_version", "type", "parent"} {
				e.mcp("apply_command", map[string]any{"ids": []int{1}, "command": w + " " + jqlQuote(p), "author": "claude-test", "dry_run": true})
			}
			e.mcp("bulk_update", map[string]any{"ids": []int{1}, "status": p, "author": "claude-test"})
			e.mcp("bulk_update", map[string]any{"ids": []int{1}, "assignee": p, "sprint": p, "fix_version": p, "author": "claude-test", "dry_run": true})
		})
	}

	// Каждое поле JQL × оператор × опасное значение: не 500; при «=», IN и «~» обычные задачи не возвращаются.
	t.Run("jql-matrix", func(t *testing.T) {
		e.t = t
		var fields []string
		for name := range jql.JqlFields {
			fields = append(fields, name)
		}
		sort.Strings(fields)
		type op struct {
			fmt     string
			noPlain bool // условие по значению: обычные задачи в ответ попасть не могут
		}
		ops := []op{{"%s = %s", true}, {"%s != %s", false}, {"%s ~ %s", true}, {"%s IN (%s)", true}, {"%s NOT IN (%s)", false},
			{"%s > %s", false}, {"%s <= %s", false}}
		for _, f := range fields {
			for _, p := range sqlPayloads {
				for _, o := range ops {
					q := fmt.Sprintf(o.fmt, f, jqlQuote(p))
					code, b := e.get("/api/v1/search?jql=" + url.QueryEscape(q))
					if code >= 500 {
						t.Fatalf("jql %s: %d %s", q, code, b)
					}
					if code == 200 && o.noPlain {
						for _, r := range rows(t, b) {
							if strings.HasPrefix(str(r, "title"), "обычная") {
								t.Fatalf("jql %s: вернулась обычная задача %q", q, str(r, "title"))
							}
						}
					}
				}
			}
			for _, q := range []string{f + " IS EMPTY", f + " IS NOT EMPTY", "ORDER BY " + f, "project = infra ORDER BY " + f + " DESC"} {
				if code, b := e.get("/api/v1/search?jql=" + url.QueryEscape(q)); code >= 500 {
					t.Fatalf("jql %s: %d %s", q, code, b)
				}
			}
		}
	})

	// Контроль: сторож не пустой — обычные задачи на месте, ничего не стёрто.
	code, b := e.get("/api/v1/issues?tag=plain")
	if code != 200 || len(rows(t, b)) != 3 {
		t.Fatalf("после прогона обычные задачи: %d %s", code, b)
	}
}

// Имена колонок в ORDER BY и в условии JQL берутся только из словарей: чужое имя — ошибка, не SQL.
func TestSQLIdentifierWhitelists(t *testing.T) {
	e := sqlWorld(t, false)
	total := func() int {
		code, b := e.get("/api/v1/issues?include_archived=1&limit=200")
		if code != 200 {
			t.Fatalf("список: %d %s", code, b)
		}
		return len(rows(t, b))
	}
	before := total()

	badSorts := []string{`id;DROP TABLE tasks`, `priority--`, `t.id DESC`, `1`, `-id;--`, `name"`, `' OR 1=1`}
	for _, path := range []string{"/api/v1/issues", "/api/v1/search?jql=" + url.QueryEscape("project = infra"), "/api/v1/projects", "/api/v1/sprints",
		"/api/v1/labels", "/api/v1/filters", "/api/v1/users", "/api/v1/notifications", "/api/v1/issues/1/comments", "/api/v1/activity",
		"/api/v1/audit", "/api/v1/workflows", "/api/v1/statuses", "/api/v1/fields", "/api/v1/projects/infra/versions"} {
		for _, s := range badSorts {
			sep := "?"
			if strings.Contains(path, "?") {
				sep = "&"
			}
			code, b := e.get(path + sep + "sort=" + url.QueryEscape(s))
			if code != 400 || !strings.Contains(string(b), "err.read.bad_param") {
				t.Errorf("%s sort=%q: %d %s", path, s, code, b)
			}
		}
	}

	badJQL := []string{
		`project = infra ORDER BY "x; DROP"`, `project = infra ORDER BY id; DROP TABLE tasks`, `project = infra ORDER BY t.id`,
		`"t.id)--" = 1`, `"x; DROP" = 1`, `id) OR (1=1 = 1`, `t.id = 1`, `1=1) --`,
	}
	for _, q := range badJQL {
		code, b := e.get("/api/v1/search?jql=" + url.QueryEscape(q))
		if code != 400 {
			t.Errorf("REST search %q: %d %s", q, code, b)
		}
		if txt, bad := e.mcp("search_tasks", map[string]any{"jql": q}); !bad {
			t.Errorf("MCP search_tasks %q принят: %s", q, txt)
		}
	}
	if after := total(); after != before {
		t.Fatalf("таблица tasks изменилась: было %d, стало %d", before, after)
	}
}

// ключ проекта вписывается в SQL литералом, поэтому всё, что не слаг, отбрасывается — виден меньше, а не больше.
func TestVisLitDropsNonSlugKeys(t *testing.T) {
	ctx := store.WithPrincipal(context.Background(), &store.Principal{Roles: map[string]string{"a'b": store.RoleEditor, "ok": store.RoleEditor, "x') OR ('1": store.RoleViewer}})
	got := store.VisLit(ctx, "t.project")
	if got != "(t.project IN ('','ok') OR t.project IS NULL)" {
		t.Fatalf("VisLit: %s", got)
	}
	bad := store.WithPrincipal(context.Background(), &store.Principal{Roles: map[string]string{"a'b": store.RoleEditor}})
	if got := store.VisLit(bad, "t.project"); got != "(t.project IN ('') OR t.project IS NULL)" {
		t.Fatalf("VisLit без слагов: %s", got)
	}
}
