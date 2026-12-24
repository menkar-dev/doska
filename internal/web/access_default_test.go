package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// Без входа отвечает только то, что нужно странице входа. Расширение списка — осознанная правка этого теста.
func TestOpenRoutesList(t *testing.T) {
	want := []string{"GET /login", "POST /login", "GET /static/style.css"}
	if !slices.Equal(openRoutes, want) {
		t.Fatalf("открытые без входа адреса: %q", openRoutes)
	}
}

// Каждый зарегистрированный адрес, кроме openRoutes, без учётных данных отвечает 401, 404 или уводит на вход —
// при любых подставных заголовках и написаниях пути.
func TestEveryRouteRequiresAuth(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	srv := httptest.NewUnstartedServer(nil)
	h, err := newEnrollingHandler(st, nil, Config{Token: testToken, HealthSecret: testHealthSecret,
		AllowedHosts: []string{srv.Listener.Addr().String()}})
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = h
	srv.Start()
	t.Cleanup(srv.Close)

	patterns := h.(interface{ muxPatterns() []string }).muxPatterns()
	var static []string
	fs.WalkDir(webFS, "web/static", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			static = append(static, strings.TrimPrefix(p, "web"))
		}
		return err
	})
	param := regexp.MustCompile(`\{[a-zA-Z]+(\.\.\.)?\}`)
	targets := map[string]bool{"GET /nosuch": true, "POST /nosuch": true, "GET /api/v1/nosuch": true, "GET /login/nosuch": true}
	for _, p := range patterns {
		// Каждый путь — всеми методами, и теми, на которые он не зарегистрирован.
		methods := []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}
		path := p
		if _, rest, ok := strings.Cut(p, " "); ok {
			path = rest
		}
		path = param.ReplaceAllString(strings.ReplaceAll(path, "{$}", ""), "1")
		paths := []string{path}
		if path == "/static/" {
			paths = append(paths, static...)
		}
		for _, m := range methods {
			for _, q := range paths {
				targets[m+" "+q] = true
			}
		}
	}
	if len(patterns) < 150 || len(static) < 15 {
		t.Fatalf("адресов %d, файлов статики %d — обход неполон", len(patterns), len(static))
	}
	disguises := []struct {
		name string
		opts []reqOpt
	}{
		{"прямо", nil},
		{"чужой Host", []reqOpt{hostHdr("evil.example")}},
		{"X-Forwarded-*", []reqOpt{header("X-Forwarded-For", "127.0.0.1"), header("X-Forwarded-Proto", "https"),
			header("X-Forwarded-Host", "localhost"), header("X-Real-IP", "127.0.0.1")}},
	}
	open := map[string]bool{}
	for _, o := range openRoutes {
		open[o] = true
	}
	denied := func(resp *http.Response) bool {
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusNotFound:
			return true
		case http.StatusSeeOther:
			return strings.HasPrefix(resp.Header.Get("Location"), "/login")
		}
		return false
	}
	check := func(name, method, path string, opts []reqOpt) {
		resp, _ := do(t, method, srv.URL+path, "", opts...)
		// Чужой Host отсекается раньше проверки входа.
		if !denied(resp) && !(name == "чужой Host" && resp.StatusCode == http.StatusForbidden) {
			t.Errorf("%s: %s %s без входа: %d %s", name, method, path, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	for target := range targets {
		method, path, _ := strings.Cut(target, " ")
		if open[target] {
			continue
		}
		for _, d := range disguises {
			check(d.name, method, path, d.opts)
		}
		for _, prefix := range []string{"/static/..", "/login/..", "/static/%2e%2e", "/"} {
			check("путь "+prefix, method, prefix+path, nil)
		}
	}
	for _, o := range openRoutes {
		method, path, _ := strings.Cut(o, " ")
		for _, p := range []string{"/x/.." + path, "/" + path} {
			check("окольный путь", method, p, nil)
		}
	}
	if resp, body := do(t, "GET", srv.URL+"/login", ""); resp.StatusCode != 200 || strings.Contains(body, "<script") ||
		strings.Contains(body, "/lang") {
		t.Errorf("страница входа: %d %s", resp.StatusCode, body)
	}
}

// Всё, что загружает страница входа, открыто без входа.
func TestLoginPageAssetsAreOpen(t *testing.T) {
	srv, _ := newSecureServer(t)
	_, page := do(t, "GET", srv.URL+"/login", "")
	for _, m := range regexp.MustCompile(`(?:href|src)="(/[^"]*)"`).FindAllStringSubmatch(page, -1) {
		if resp, _ := do(t, "GET", srv.URL+m[1], ""); resp.StatusCode != 200 {
			t.Errorf("%s: %d", m[1], resp.StatusCode)
		}
	}
}

// Язык на странице входа меняется её же параметром.
func TestLoginPageLanguage(t *testing.T) {
	srv, _ := newSecureServer(t)
	resp, _ := do(t, "GET", srv.URL+"/login?lang=ru&next=%2Fbacklog", "")
	if resp.StatusCode != 303 || resp.Header.Get("Location") != "/login?next=%2Fbacklog" || len(resp.Cookies()) != 1 ||
		resp.Cookies()[0].Name != langCookie || resp.Cookies()[0].Value != "ru" {
		t.Fatalf("%d %q %v", resp.StatusCode, resp.Header.Get("Location"), resp.Cookies())
	}
	resp, _ = do(t, "GET", srv.URL+"/login?lang=xx&next=%2F%2Fevil.example", "")
	if len(resp.Cookies()) != 0 || resp.Header.Get("Location") != "/login?next=%2F" {
		t.Errorf("мусор принят: %v %q", resp.Cookies(), resp.Header.Get("Location"))
	}
}

// После входа статика и проба связи отдаются, листинга нет.
func TestStaticAndPingWithSession(t *testing.T) {
	srv, _ := usersServer(t)
	owner := mustLogin(t, srv, "owner", "owner-password-1")
	owner.want(t, "GET", "/static/app.js", nil, 200)
	owner.want(t, "GET", "/api/v1/ping", nil, 204)
	owner.want(t, "GET", "/static/", nil, 404)
	if resp, _ := do(t, "GET", srv.URL+"/api/v1/ping", ""); resp.StatusCode != 401 {
		t.Errorf("проба связи без входа: %d", resp.StatusCode)
	}
}

// HealthRequest проходит проверку Host: стучится на loopback, а называется именем из ALLOWED_HOSTS.
func TestHealthRequest(t *testing.T) {
	req, err := HealthRequest(":8080", []string{"*", "board.example"}, "s")
	if err != nil {
		t.Fatal(err)
	}
	if req.URL.String() != "http://127.0.0.1:8080/healthz" || req.Host != "board.example" || req.Header.Get(healthHeader) != "s" {
		t.Errorf("%s Host %s %v", req.URL, req.Host, req.Header)
	}
}
