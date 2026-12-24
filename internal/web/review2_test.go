package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

func login(t *testing.T, srv *httptest.Server) *http.Cookie {
	t.Helper()
	resp, _ := do(t, "POST", srv.URL+"/login", "token="+testToken+"&next=%2F",
		header("Content-Type", "application/x-www-form-urlencoded"))
	for _, c := range resp.Cookies() {
		if c.Name == authCookie {
			return c
		}
	}
	t.Fatalf("вход не выдал cookie: %d", resp.StatusCode)
	return nil
}

func withCk(ck *http.Cookie) reqOpt {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: ck.Name, Value: ck.Value}) }
}

func TestSessionExpiryRevocationAndMCP(t *testing.T) {
	srv, _ := newSecureServer(t)
	ck := login(t, srv)
	if ck.MaxAge != int(store.SessionTTL/time.Second) || ck.Secure {
		t.Fatalf("cookie: MaxAge %d, Secure %v (по http Secure не ставится)", ck.MaxAge, ck.Secure)
	}
	if resp, _ := do(t, "GET", srv.URL+"/api/tasks", "", withCk(ck)); resp.StatusCode != 200 {
		t.Fatalf("API с cookie: %d", resp.StatusCode)
	}
	// Cookie интерфейса на /mcp не годится.
	if resp, _ := do(t, "POST", srv.URL+"/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, withCk(ck),
		header("Content-Type", "application/json"), header("Accept", "application/json, text/event-stream")); resp.StatusCode != 401 {
		t.Fatalf("/mcp с cookie: %d", resp.StatusCode)
	}
	// Выход отзывает сессию на сервере: та же cookie больше не пускает.
	do(t, "POST", srv.URL+"/logout", "", withCk(ck), header("Origin", srv.URL))
	if resp, _ := do(t, "GET", srv.URL+"/api/tasks", "", withCk(ck)); resp.StatusCode != 401 {
		t.Fatalf("cookie после выхода: %d", resp.StatusCode)
	}
	// Подделка: прежняя статичная cookie, чужая подпись, истёкший срок.
	now := time.Now()
	for name, v := range map[string]string{
		"старая статичная": strings.Repeat("ab", 32),
		"чужая подпись":    sessionCookie("другой-токен-0123456789", "x", now, now.Add(time.Hour)),
		"истекла":          sessionCookie(testToken, "x", now.Add(-48*time.Hour), now.Add(-time.Hour)),
		"срок дальше TTL":  sessionCookie(testToken, "x", now, now.Add(2*store.SessionTTL)),
	} {
		if resp, _ := do(t, "GET", srv.URL+"/api/tasks", "", withCk(&http.Cookie{Name: authCookie, Value: v})); resp.StatusCode != 401 {
			t.Errorf("%s: %d", name, resp.StatusCode)
		}
	}
	// Подпись верна и срок не вышел, но сессии нет в базе — не пускает.
	if resp, _ := do(t, "GET", srv.URL+"/api/tasks", "", withCk(&http.Cookie{Name: authCookie,
		Value: sessionCookie(testToken, strings.Repeat("0", 32), now, now.Add(time.Hour))})); resp.StatusCode != 401 {
		t.Fatalf("неизвестная сессия: %d", resp.StatusCode)
	}
}

func TestSecureCookieBehindProxyOnlyWhenTrusted(t *testing.T) {
	c := Config{Token: testToken}
	r := httptest.NewRequest("POST", "/login", nil)
	r.Header.Set("X-Forwarded-Proto", "https")
	if c.secure(r) {
		t.Fatal("X-Forwarded-Proto без TRUST_FORWARDED_PROTO")
	}
	c.TrustForwardedProto = true
	if !c.secure(r) {
		t.Fatal("с TRUST_FORWARDED_PROTO")
	}
}

func TestSafeNext(t *testing.T) {
	for in, want := range map[string]string{
		"/backlog?x=1":      "/backlog?x=1",
		"/browse/5":         "/browse/5",
		"//evil.example":    "/",
		"/\\evil.example":   "/",
		"/\t/evil.example":  "/",
		"/\n/evil.example":  "/",
		"/\x00x":            "/",
		"/a\\b":             "/",
		"https://evil":      "/",
		"":                  "/",
		"evil.example":      "/",
		"/%2F%2Fevil":       "/%2F%2Fevil", // закодированное браузер не раскроет в путь хоста
		"/settings?wf=2#ab": "/settings?wf=2#ab",
	} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q, ждали %q", in, got, want)
		}
	}
}

func TestHostAllowedPortsAndIPv6(t *testing.T) {
	allowed := ParseHosts("127.0.0.1:8095, [::1]:8095, ::2, [fe80::1], taskboard.nebula")
	for host, want := range map[string]bool{
		"127.0.0.1:8095":       true,
		"127.0.0.1:9999":       false, // другой порт
		"127.0.0.1":            false,
		"[::1]:8095":           true,
		"[::1]:9000":           false,
		"[::2]:1234":           true, // голый IPv6 — с любым портом
		"[fe80::1]:80":         true,
		"taskboard.nebula:443": true,
		"TASKBOARD.nebula":     true,
		"evil.example:8095":    false,
		"[::3]:8095":           false,
	} {
		if got := hostAllowed(allowed, host); got != want {
			t.Errorf("hostAllowed(%q) = %v, ждали %v", host, got, want)
		}
	}
}

func TestCSRFVariants(t *testing.T) {
	srv, st := newSecureServer(t)
	id := store.Mk(t, st, "цель")
	ck := login(t, srv)
	js := header("Content-Type", "application/json")
	evil := header("Origin", "http://evil.example")
	// Только Origin, без Sec-Fetch-Site (старый браузер, другой клиент).
	if resp, _ := do(t, "POST", srv.URL+"/api/tasks", `{"title":"x"}`, withCk(ck), js, evil); resp.StatusCode != 403 {
		t.Fatalf("POST с чужим Origin без Sec-Fetch-Site: %d", resp.StatusCode)
	}
	// Кросс-сайтовый DELETE.
	if resp, _ := do(t, "DELETE", srv.URL+"/api/labels/x?confirm=0", "", withCk(ck), evil, header("Sec-Fetch-Site", "cross-site")); resp.StatusCode != 403 {
		t.Fatalf("кросс-сайтовый DELETE: %d", resp.StatusCode)
	}
	if resp, _ := do(t, "PATCH", srv.URL+"/api/tasks/"+store.Itoa(id), `{"title":"y"}`, withCk(ck), js, evil); resp.StatusCode != 403 {
		t.Fatalf("PATCH с чужим Origin: %d", resp.StatusCode)
	}
	if tk, _ := st.Get(context.Background(), id); tk.Title != "цель" {
		t.Fatal("отклонённый запрос изменил задачу")
	}
}

func TestLoginAndBearerRateLimit(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(nil)
	lim := NewLimiter(3, time.Hour)
	h, err := newEnrollingHandler(st, nil, Config{Token: testToken, AllowedHosts: []string{srv.Listener.Addr().String()}, Limiter: lim})
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = h
	srv.Start()
	t.Cleanup(func() { srv.Close(); st.Close() })
	form := header("Content-Type", "application/x-www-form-urlencoded")
	do(t, "POST", srv.URL+"/login", "token=nope", form)
	do(t, "GET", srv.URL+"/api/tasks", "", bearer("nope"))
	do(t, "GET", srv.URL+"/api/tasks", "", bearer("nope"))
	if resp, _ := do(t, "POST", srv.URL+"/login", "token=nope", form); resp.StatusCode != 429 {
		t.Fatalf("после трёх неудач вход: %d, ждали 429", resp.StatusCode)
	}
	if resp, _ := do(t, "GET", srv.URL+"/api/tasks", "", bearer("nope")); resp.StatusCode != 429 {
		t.Fatalf("после трёх неудач Bearer: %d", resp.StatusCode)
	}
	// Ведро пополняется: через час снова можно.
	lim.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if resp, _ := do(t, "GET", srv.URL+"/api/tasks", "", bearer("nope")); resp.StatusCode != 401 {
		t.Fatalf("после пополнения: %d", resp.StatusCode)
	}
}

func TestBearerCannotSignAsOwner(t *testing.T) {
	srv, st := newSecureServer(t)
	if _, err := st.CreateProject(context.Background(), store.ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	js := header("Content-Type", "application/json")
	for _, body := range []string{`{"title":"x"}`, `{"title":"x","author":"владелец"}`, `{"title":"x","author":" Owner "}`} {
		if resp, out := do(t, "POST", srv.URL+"/api/tasks", body, bearer(testToken), js); resp.StatusCode != 403 {
			t.Fatalf("%s по токену: %d %s", body, resp.StatusCode, out)
		}
	}
	if resp, _ := do(t, "POST", srv.URL+"/api/tasks", `{"title":"x","project":"infra","author":"скрипт"}`, bearer(testToken), js); resp.StatusCode != 201 {
		t.Fatalf("своим именем: %d", resp.StatusCode)
	}
	if resp, _ := do(t, "DELETE", srv.URL+"/api/labels/nope?confirm=0", "", bearer(testToken)); resp.StatusCode != 403 {
		t.Fatalf("DELETE без author по токену: %d", resp.StatusCode)
	}
	// Из интерфейса (cookie) владелец подписывается как обычно.
	ck := login(t, srv)
	if resp, _ := do(t, "POST", srv.URL+"/api/tasks", `{"title":"y","project":"infra","author":"владелец"}`, withCk(ck), js); resp.StatusCode != 201 {
		t.Fatalf("владелец из интерфейса: %d", resp.StatusCode)
	}
	if l := store.MustList(t, st, store.Filter{}); len(l) != 2 {
		t.Fatalf("задач %d", len(l))
	}
}

func TestHealthzDoesNotLeak(t *testing.T) {
	store.SkipPG(t, "снимки базы (VACUUM INTO) — только SQLite; бэкап Postgres — DOSKA-128")
	dir := t.TempDir()
	st, err := store.OpenFile(t, filepath.Join(dir, "tb.db"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	bk := store.NewBackups(st, filepath.Join(dir, "backups"), 3)
	// Копия не удалась: каталог снимков — файл.
	os.WriteFile(filepath.Join(dir, "backups"), []byte("x"), 0o600)
	bk.Run(context.Background())
	h, _ := newEnrollingHandler(st, bk, Config{AllowedHosts: []string{"*"}, HealthSecret: testHealthSecret})
	srv := httptest.NewServer(h)
	defer srv.Close()
	if body := string(healthz(t, srv)); body != "degraded\n" {
		t.Fatalf("healthz при неудачной копии: %q", body)
	}
}
