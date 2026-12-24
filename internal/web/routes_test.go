package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

var clock = regexp.MustCompile(`"at":"[^"]*"`)

// Каждый маршрут таблицы отвечает под /api/v1 и под старым /api одинаково:
// код, тело и ключевые заголовки. Несуществующие id дают отказ без побочных
// эффектов, поэтому повтор запроса возвращает то же тело.
func TestRoutesV1MatchLegacy(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.CreateProject(context.Background(), store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	h, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	a := h.(interface{ appRoutes() []route }).appRoutes()
	if len(a) != 136 {
		t.Fatalf("в таблице %d маршрутов", len(a))
	}

	do := func(method, path string, body any) (int, string, http.Header) {
		var rd io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.URL+path, rd)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(out), resp.Header
	}
	same := func(method, tail string, body any) (int, string) {
		t.Helper()
		path, query, _ := strings.Cut(tail, "?")
		if query != "" {
			query = "?" + query
		}
		oc, ob, oh := do(method, "/api"+legacyPath(path)+query, body)
		nc, nb, nh := do(method, "/api/v1"+tail, body)
		ob, nb = clock.ReplaceAllString(ob, `"at":"-"`), clock.ReplaceAllString(nb, `"at":"-"`)
		if oc != nc || ob != nb {
			t.Errorf("%s %s: старый %d %q, v1 %d %q", method, tail, oc, ob, nc, nb)
		}
		for _, k := range []string{"Content-Type", "Cache-Control", "Content-Disposition", "Www-Authenticate", "Location"} {
			if oh.Get(k) != nh.Get(k) {
				t.Errorf("%s %s: заголовок %s: %q и %q", method, tail, k, oh.Get(k), nh.Get(k))
			}
		}
		return nc, nb
	}

	for _, r := range a {
		p := strings.NewReplacer("{id}", "999999", "{key}", "nokey").Replace(r.Path)
		var body any
		if r.Method != "GET" && r.Method != "DELETE" {
			body = map[string]any{}
		}
		if r.Method == "POST" && (r.Path == "/admin/backup" || r.Path == "/sprints") || r.Path == "/demo" && r.Method != "GET" {
			continue // побочный эффект даже при пустом теле: второй вызов дал бы другое тело
		}
		same(r.Method, p, body)
	}

	// Живые данные: созданная карточка, список, журнал с курсором.
	var made struct {
		ID  int64  `json:"id"`
		Key string `json:"key"`
	}
	json.Unmarshal(call(t, srv, "POST", "/api/v1/issues", map[string]any{"title": "one", "project": "infra", "author": "test"}, 201), &made)
	for i := 0; i < 3; i++ {
		call(t, srv, "POST", "/api/tasks/"+made.Key+"/comments", map[string]any{"text": "c", "author": "test"}, 201)
	}
	for _, p := range []string{
		"/issues", "/issues?limit=1", "/issues/" + made.Key, "/issues/" + made.Key + "/comments",
		"/issues/" + made.Key + "/events", "/issues/" + made.Key + "/worklog", "/issues/" + made.Key + "/watchers",
		"/issues/" + made.Key + "/attachments", "/projects", "/projects/infra/versions", "/meta", "/fields", "/summary", "/sprints",
		"/search?jql=project%20%3D%20infra", "/status", "/dashboard", "/notifications", "/filters", "/labels",
	} {
		if c, _ := same("GET", p, nil); c != 200 {
			t.Errorf("GET %s: %d", p, c)
		}
	}
	// Курсор, выданный старым путём, принимается v1, и наоборот.
	var pg journalPage
	json.Unmarshal(call(t, srv, "GET", "/api/tasks/"+made.Key+"/comments?limit=1", nil, 200), &pg)
	if pg.NextCursor == nil {
		t.Fatal("нет курсора")
	}
	same("GET", "/issues/"+made.Key+"/comments?limit=1&cursor="+*pg.NextCursor, nil)
	call(t, srv, "GET", "/api/v1/issues/"+made.Key+"/comments?limit=1&cursor="+*pg.NextCursor, nil, 200)
}

// Охрана по токену и автору одинакова на обоих путях: без токена, bearer с автором-владельцем, admin.
func TestRoutesV1GuardsMatchLegacy(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}, Token: "sekret"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	do := func(method, path, tok string) (int, string) {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	for _, c := range []struct{ method, legacy, v1, tok string }{
		{"GET", "/api/tasks", "/api/v1/issues", ""},
		{"PATCH", "/api/tasks/1?author=owner", "/api/v1/issues/1?author=owner", "sekret"},
		{"POST", "/api/tasks/1/comments?author=", "/api/v1/issues/1/comments?author=", "sekret"},
		{"POST", "/api/admin/backup", "/api/v1/admin/backup", ""},
	} {
		oc, ob := do(c.method, c.legacy, c.tok)
		nc, nb := do(c.method, c.v1, c.tok)
		if oc != nc || ob != nb || oc < 400 {
			t.Errorf("%s %s: старый %d %q, v1 %d %q", c.method, c.v1, oc, ob, nc, nb)
		}
	}
}
