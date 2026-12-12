package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Сторож SQL-инъекций: значения со спецсимволами SQL в фильтрах REST, MCP и JQL не дают 500,
// не возвращают лишних строк и находятся как есть. Идёт и на SQLite, и на Postgres (-tags pg).
var sqlPayloads = []string{
	`'`, `''`, `--`, `;`, `"`, `\`, `%`, `_`,
	`" OR 1=1`, `' OR '1'='1`, `x') OR ('1'='1`, `'; DROP TABLE tasks; --`, `\' OR 1=1 --`, `a" OR "1"="1`,
}

// Сид: по задаче на каждое значение (заголовок, описание, исполнитель, метка, автор комментария)
// и несколько обычных: инъекция вида OR 1=1 вернула бы и их.
type sqlEnv struct {
	t    *testing.T
	base string
}

func (e sqlEnv) get(path string) (int, []byte) {
	e.t.Helper()
	resp, err := http.Get(e.base + path)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func (e sqlEnv) send(method, path string, body any) (int, []byte) {
	e.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, e.base+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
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

func TestSQLInjectionGuard(t *testing.T) {
	srv := newTestServer(t)
	e := sqlEnv{t, srv.URL}
	for i := 0; i < 3; i++ {
		call(t, srv, "POST", "/api/tasks", map[string]any{"project": "infra", "title": fmt.Sprintf("обычная %d", i), "assignee": "ivan", "tags": []string{"plain"}, "create_labels": true}, 201)
	}
	tagOK := map[string]bool{}
	for i, p := range sqlPayloads {
		body := map[string]any{"project": "infra", "title": fmt.Sprintf("seed%d %s", i, p), "description": "d " + p, "assignee": p, "author": p,
			"tags": []string{p}, "create_labels": true}
		var created map[string]any
		code, b := e.send("POST", "/api/tasks", body)
		if code != 201 {
			// метка со спецсимволами могла не пройти проверку — заводим без неё: остальное проверяем всё равно
			delete(body, "tags")
			if code, b = e.send("POST", "/api/tasks", body); code != 201 {
				t.Fatalf("создание %q: %d %s", p, code, b)
			}
		} else {
			tagOK[p] = true
		}
		_ = json.Unmarshal(b, &created)
		id := int64(created["id"].(float64))
		call(t, srv, "POST", fmt.Sprintf("/api/tasks/%d/comments", id), map[string]any{"author": p, "text": "c " + p}, 201)
	}

	// exact: фильтр равенства — вернуться должна ровно задача этого значения (want=1) либо ничего (want=0).
	exact := func(t *testing.T, what, path string, want int, field string, p string) {
		t.Helper()
		code, b := e.get(path)
		if code >= 500 {
			t.Fatalf("%s %q: %d %s", what, p, code, b)
		}
		if code != 200 {
			return // 4xx на заведомо кривое значение допустимо, главное — не 500
		}
		rs := rows(t, b)
		if len(rs) != want {
			t.Fatalf("%s %q: строк %d, ждали %d: %s", what, p, len(rs), want, b)
		}
		for _, r := range rs {
			if field != "" && str(r, field) != p {
				t.Fatalf("%s %q: лишняя строка %s=%q", what, p, field, str(r, field))
			}
		}
	}
	for _, p := range sqlPayloads {
		p := p
		qp := url.QueryEscape(p)
		t.Run("rest/"+p, func(t *testing.T) {
			exact(t, "assignee", "/api/v1/issues?assignee="+qp, 1, "assignee", p)
			if tagOK[p] {
				exact(t, "tag", "/api/v1/issues?tag="+qp, 1, "", p)
			} else {
				exact(t, "tag", "/api/v1/issues?tag="+qp, 0, "", p)
			}
			for _, f := range []string{"project", "sprint", "fix_version"} {
				exact(t, f, "/api/v1/issues?"+f+"="+qp, 0, "", p)
			}
			code, b := e.get("/api/v1/issues?q=" + qp)
			if code != 200 {
				t.Fatalf("q %q: %d %s", p, code, b)
			}
			rs := rows(t, b)
			if len(rs) < 1 {
				t.Fatalf("q %q не нашёл свою задачу: %s", p, b)
			}
			for _, r := range rs {
				if txt := strings.ToLower(str(r, "title") + str(r, "description")); !strings.Contains(txt, strings.ToLower(p)) {
					t.Fatalf("q %q: лишняя строка %q", p, str(r, "title"))
				}
			}

			exact(t, "jql assignee", "/api/v1/search?jql="+url.QueryEscape("assignee = "+jqlQuote(p)), 1, "assignee", p)
			exact(t, "jql project", "/api/v1/search?jql="+url.QueryEscape("project = "+jqlQuote(p)), 0, "", p)
			exact(t, "jql label", "/api/v1/search?jql="+url.QueryEscape("label = "+jqlQuote(p)), map[bool]int{true: 1, false: 0}[tagOK[p]], "", p)
			code, b = e.get("/api/v1/search?jql=" + url.QueryEscape("text ~ "+jqlQuote(p)))
			if code != 200 || len(rows(t, b)) < 1 {
				t.Fatalf("jql text ~ %q: %d %s", p, code, b)
			}
			for _, r := range rows(t, b) {
				if txt := strings.ToLower(str(r, "title") + str(r, "description")); !strings.Contains(txt, strings.ToLower(p)) {
					t.Fatalf("jql text ~ %q: лишняя строка %q", p, str(r, "title"))
				}
			}
			// Сырое значение как весь запрос: синтаксическая ошибка — 400, но не 500.
			if code, b = e.get("/api/v1/search?jql=" + qp); code >= 500 {
				t.Fatalf("jql=%q: %d %s", p, code, b)
			}
			for _, path := range []string{"/api/v1/jql/suggest?q=" + qp, "/api/v1/command/suggest?q=" + qp, "/api/v1/notifications?who=" + qp,
				"/api/v1/issues/1/comments?author=" + qp + "&role=" + qp, "/api/v1/issues/1/events?author=" + qp + "&role=" + qp} {
				if code, b = e.get(path); code >= 500 {
					t.Fatalf("%s: %d %s", path, code, b)
				}
			}
			// Лента: автор — ровно значение; свой комментарий находится, чужие — нет.
			code, b = e.get("/api/v1/activity?author=" + qp)
			if code != 200 {
				t.Fatalf("activity author %q: %d %s", p, code, b)
			}
			if rs = rows(t, b); len(rs) < 1 {
				t.Fatalf("activity author %q не нашёл свой комментарий: %s", p, b)
			}
			for _, r := range rs {
				if str(r, "author") != p {
					t.Fatalf("activity author %q: лишняя строка автора %q", p, str(r, "author"))
				}
			}
			if code, b = e.get("/api/v1/activity?project=" + qp); code >= 500 {
				t.Fatalf("activity project %q: %d %s", p, code, b)
			} else if code == 200 && len(rows(t, b)) != 0 {
				t.Fatalf("activity project %q вернула строки: %s", p, b)
			}
		})

		t.Run("mcp/"+p, func(t *testing.T) {
			tool := func(name string, args map[string]any) (string, bool) {
				txt, bad := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": name, "arguments": args}))
				if bad {
					low := strings.ToLower(txt)
					for _, s := range []string{"internal server error", "sqlstate", "syntax error at", "near \"", "unrecognized token", "sql logic"} {
						if strings.Contains(low, s) {
							t.Fatalf("%s %v: ошибка базы наружу: %s", name, args, txt)
						}
					}
				}
				return txt, bad
			}
			count := func(name string, args map[string]any, want int, field string) {
				t.Helper()
				txt, bad := tool(name, args)
				if bad {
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
			count("list_tasks", map[string]any{"tag": p}, map[bool]int{true: 1, false: 0}[tagOK[p]], "")
			count("list_tasks", map[string]any{"project": p}, 0, "")
			count("search_tasks", map[string]any{"jql": "assignee = " + jqlQuote(p)}, 1, "assignee")
			count("search_tasks", map[string]any{"jql": "project = " + jqlQuote(p)}, 0, "")
			tool("search_tasks", map[string]any{"jql": p})
			count("project_activity", map[string]any{"author": p}, -1, "author")
			count("project_activity", map[string]any{"project": p}, 0, "")
			if txt, bad := tool("list_tasks", map[string]any{"q": p}); bad || len(rows(t, []byte(txt))) < 1 {
				t.Fatalf("list_tasks q %q: %v %s", p, bad, txt)
			}
			tool("jql_suggest", map[string]any{"q": p})
			tool("my_notifications", map[string]any{"author": p})
		})
	}

	// Контроль: сторож не пустой — все обычные задачи на месте, ничего не стёрто.
	code, b := e.get("/api/v1/issues?tag=plain")
	if code != 200 || len(rows(t, b)) != 3 {
		t.Fatalf("после прогона обычные задачи: %d %s", code, b)
	}
}

// Имена колонок в ORDER BY и в условии JQL берутся только из словарей: чужое имя — ошибка, не SQL.
func TestSQLIdentifierWhitelists(t *testing.T) {
	srv := newTestServer(t)
	e := sqlEnv{t, srv.URL}
	for i := 0; i < 3; i++ {
		call(t, srv, "POST", "/api/tasks", map[string]any{"project": "infra", "title": fmt.Sprintf("t%d", i)}, 201)
	}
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
		txt, bad := toolText(t, mcpCall(t, srv, "tools/call", map[string]any{"name": "search_tasks", "arguments": map[string]any{"jql": q}}))
		if !bad || strings.Contains(strings.ToLower(txt), "internal server error") || strings.Contains(strings.ToLower(txt), "sqlstate") {
			t.Errorf("MCP search_tasks %q: bad=%v %s", q, bad, txt)
		}
	}
	if after := total(); after != before || before != 3 {
		t.Fatalf("таблица tasks изменилась: было %d, стало %d", before, after)
	}
}
