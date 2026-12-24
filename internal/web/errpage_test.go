package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// uiRoutes — все GET-адреса интерфейса из кода, с заведомо отсутствующим объектом на месте {…}.
func uiRoutes(t *testing.T) []string {
	t.Helper()
	files, _ := filepath.Glob("*.go")
	var src strings.Builder
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src.Write(b)
	}
	var out []string
	for _, m := range regexp.MustCompile(`mux\.Handle(?:Func)?\("(?:GET )?(/[^"]*)"`).FindAllStringSubmatch(src.String(), -1) {
		if strings.HasPrefix(m[1], "/api/") || m[1] == "/mcp" || m[1] == "/healthz" {
			continue
		}
		p := strings.ReplaceAll(m[1], "{$}", "")
		out = append(out, regexp.MustCompile(`\{[a-z]+\}`).ReplaceAllString(p, "999999"))
	}
	if len(out) < 20 {
		t.Fatalf("адресов интерфейса в коде: %d", len(out))
	}
	bad := url.QueryEscape("statsu = <script>")
	return append(out,
		"/nosuch", "/static/nosuch.js", "/sprints/abc", "/browse/NOPE-1", "/t/NOPE-1", "/settings/projects/nope",
		"/?jql="+bad, "/?bq="+bad, "/backlog?jql="+bad, "/search?jql="+bad, "/search?filter=999999",
		"/?priority=zz", "/backlog?priority=zz", "/?project=nope", "/sprints/plan?sprint=999999",
		"/reports?project=nope&sprint=999999", "/releases?project=nope", "/activity?project=nope",
		"/settings/workspace?wf=999999", "/login/nosuch", "/logout", "/lang")
}

// noText — отказ браузеру всегда страницей: ни text/plain, ни JSON.
func noText(t *testing.T, who, target string, resp *http.Response, body string) {
	t.Helper()
	ct := resp.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "text/plain") || resp.StatusCode >= 400 && !strings.HasPrefix(ct, "text/html") {
		t.Errorf("%s %s: %d %s: %.200s", who, target, resp.StatusCode, ct, body)
	}
}

func TestNoPlainTextForBrowser(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	owner := mustLogin(t, srv, "owner", "owner-password-1")
	owner.want(t, "POST", "/api/v1/users", map[string]any{"username": "plain", "password": "plain-password-1", "author": "owner"}, 201)
	plain := mustLogin(t, srv, "plain", "plain-password-1")
	routes := uiRoutes(t)
	for who, s := range map[string]*sess{"владелец": owner, "без прав": plain, "без входа": nil} {
		for _, p := range routes {
			var opts []reqOpt
			if s != nil {
				opts = append(opts, func(r *http.Request) { r.AddCookie(s.cookie) })
			}
			resp, body := do(t, "GET", srv.URL+p, "", opts...)
			noText(t, who, p, resp, body)
			resp, body = do(t, "POST", srv.URL+p, "", opts...)
			noText(t, who, "POST "+p, resp, body)
		}
	}
	// Отказы до маршрутов: чужое имя хоста и чужой сайт.
	resp, body := do(t, "POST", srv.URL+"/lang", "lang=ru", header("Origin", "http://evil.example"), header("Sec-Fetch-Site", "cross-site"))
	noText(t, "чужой сайт", "/lang", resp, body)
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("чужой сайт: %d", resp.StatusCode)
	}
	secure, _ := newSecureServer(t)
	resp, body = do(t, "GET", secure.URL+"/", "", hostHdr("evil.example"))
	noText(t, "чужой хост", "/", resp, body)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "ALLOWED_HOSTS") {
		t.Errorf("чужой хост: %d %s", resp.StatusCode, body)
	}
}

func TestErrorPageKeepsMenuAndStatus(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	owner := mustLogin(t, srv, "owner", "owner-password-1")
	cookie := func(r *http.Request) { r.AddCookie(owner.cookie) }
	for p, code := range map[string]int{"/browse/NOPE-1": 404, "/nosuch": 404, "/?priority=zz": 400, "/settings/projects/nope": 404} {
		resp, body := do(t, "GET", srv.URL+p, "", cookie, header("Referer", srv.URL+"/backlog"))
		if resp.StatusCode != code || !strings.Contains(body, `class="errpage"`) || !strings.Contains(body, `href="/sprints"`) ||
			!strings.Contains(body, `href="/backlog">Back</a>`) {
			t.Errorf("%s: %d, ждали %d: %.300s", p, resp.StatusCode, code, body)
		}
		_, ru := do(t, "GET", srv.URL+p, "", cookie, func(r *http.Request) { r.AddCookie(&http.Cookie{Name: langCookie, Value: "ru"}) })
		if !strings.Contains(ru, "К доске") {
			t.Errorf("%s: нет русского текста", p)
		}
	}
	// Без входа меню и данных проекта нет.
	if _, body := do(t, "GET", srv.URL+"/static/nosuch.js", ""); strings.Contains(body, "infra") || strings.Contains(body, `href="/sprints"`) {
		t.Errorf("без входа на странице ошибки меню: %.300s", body)
	}
}

// База не отвечает: раскладке неоткуда взять данные — страница всё равно есть и не выдаёт внутренних текстов.
func TestErrorPageWithDatabaseDown(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateProject(context.Background(), store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	h, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	defer server.Close()
	srv := server.URL
	st.Close()
	failed := 0
	for _, p := range uiRoutes(t) {
		resp, body := do(t, "GET", srv+p, "")
		noText(t, "без базы", p, resp, body)
		if resp.StatusCode == http.StatusInternalServerError {
			failed++
		}
		if strings.Contains(body, "database is closed") || strings.Contains(body, "sql:") {
			t.Errorf("%s: внутренний текст на странице", p)
		}
	}
	if failed == 0 {
		t.Error("ни одного 500 при закрытой базе — проверка пустая")
	}
}

func TestJqlProblemPages(t *testing.T) {
	srv, st := usersServer(t, "infra")
	owner := mustLogin(t, srv, "owner", "owner-password-1")
	cookie := func(r *http.Request) { r.AddCookie(owner.cookie) }
	q := url.QueryEscape("statsu = done")
	// Коды прежние: доска и бэклог отвечали 400, панель бэклога и поиск — 200.
	for _, c := range []struct {
		p, param string
		code     int
	}{{"/?jql=" + q, "jql", 400}, {"/?bq=" + q, "bq", 200}, {"/backlog?jql=" + q, "jql", 400}, {"/search?jql=" + q, "jql", 200}} {
		p, param := c.p, c.param
		resp, body := do(t, "GET", srv.URL+p, "", cookie)
		for _, want := range []string{`data-jql-problem="` + param + `"`, "Position 1", "no field", "<mark>statsu</mark>",
			"status = done</a>", "The query was not applied", `href="/sprints"`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s: нет %q", p, want)
			}
		}
		if resp.StatusCode != c.code || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
			t.Errorf("%s: %d %s", p, resp.StatusCode, resp.Header.Get("Content-Type"))
		}
	}
	x := `<script>alert(1)</script> = 1`
	for _, p := range []string{"/?jql=", "/?bq=", "/backlog?jql=", "/search?jql="} {
		if _, body := do(t, "GET", srv.URL+p+url.QueryEscape(x), "", cookie); strings.Contains(body, "<script>alert") {
			t.Errorf("%s: запрос не экранирован", p)
		}
	}
	// Сохранённый фильтр, ставший неверным: страница поиска с его запросом в поле.
	f, err := st.CreateFilter(context.Background(), store.FilterInput{Name: store.Ptr("мой"), JQL: store.Ptr("project = infra"), Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.Exec(`UPDATE saved_filters SET jql = ? WHERE id = ?`, "statsu = done", f.ID); err != nil {
		t.Fatal(err)
	}
	resp, body := do(t, "GET", srv.URL+"/search?filter="+strconv.FormatInt(f.ID, 10), "", cookie)
	if resp.StatusCode != 200 || !strings.Contains(body, `value="statsu = done"`) || !strings.Contains(body, "jql=status") {
		t.Errorf("фильтр: %d %.400s", resp.StatusCode, body)
	}
}
