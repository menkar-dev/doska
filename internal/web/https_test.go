package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

func behindTLS(t *testing.T, cfg Config) (*httptest.Server, *store.Store) {
	t.Helper()
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.SetPassword(context.Background(), store.OwnerUser, "owner-password-1"); err != nil {
		t.Fatal(err)
	}
	cfg.Token, cfg.AllowedHosts = testToken, []string{"*"}
	h, err := newEnrollingHandler(st, nil, cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv, st
}

const ownerForm = "username=owner&password=owner-password-1"

func postLogin(t *testing.T, srv *httptest.Server, opts ...reqOpt) *http.Response {
	t.Helper()
	resp, _ := do(t, "POST", srv.URL+"/login", ownerForm, append(opts, header("Content-Type", "application/x-www-form-urlencoded"))...)
	return resp
}

func TestHTTPSOnlyCookieAndHSTS(t *testing.T) {
	srv, _ := behindTLS(t, Config{HTTPSOnly: true})
	ext, tls := hostHdr("board.example"), header("X-Forwarded-Proto", "https")
	resp := postLogin(t, srv, ext, tls)
	if resp.StatusCode != 303 || len(resp.Cookies()) != 1 || resp.Header.Get("Strict-Transport-Security") == "" {
		t.Fatalf("вход по https: %d %v %v", resp.StatusCode, resp.Cookies(), resp.Header)
	}
	ck := resp.Cookies()[0]
	if ck.Name != "__Host-"+authCookie || !ck.Secure || !ck.HttpOnly || ck.Path != "/" || ck.Domain != "" {
		t.Fatalf("cookie: %+v", ck)
	}
	with := func(name string) reqOpt {
		return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: name, Value: ck.Value}) }
	}
	if resp, _ := do(t, "GET", srv.URL+"/api/v1/ping", "", ext, tls, with(ck.Name)); resp.StatusCode != 204 {
		t.Errorf("cookie по https: %d", resp.StatusCode)
	}
	if resp, _ := do(t, "GET", srv.URL+"/api/v1/ping", "", ext, tls, with(authCookie)); resp.StatusCode != 401 {
		t.Errorf("имя без префикса по https принято: %d", resp.StatusCode)
	}
	// Без признака TLS на внешнем имени вход по cookie не выдаётся и не принимается.
	if resp := postLogin(t, srv, ext); resp.StatusCode != 403 || len(resp.Cookies()) != 0 {
		t.Errorf("вход по http: %d %v", resp.StatusCode, resp.Cookies())
	}
	if resp, _ := do(t, "GET", srv.URL+"/api/v1/ping", "", ext, with(authCookie)); resp.StatusCode != 401 {
		t.Errorf("cookie по http: %d", resp.StatusCode)
	}
	// С самой машины вход работает как раньше.
	local := postLogin(t, srv)
	if local.StatusCode != 303 || len(local.Cookies()) != 1 || local.Cookies()[0].Secure || local.Cookies()[0].Name != authCookie ||
		local.Header.Get("Strict-Transport-Security") != "" {
		t.Fatalf("вход с localhost: %d %+v", local.StatusCode, local.Cookies())
	}
}

func TestWithoutHTTPSOnlyNothingChanges(t *testing.T) {
	srv, _ := behindTLS(t, Config{})
	resp := postLogin(t, srv, hostHdr("board.example"))
	if resp.StatusCode != 303 || len(resp.Cookies()) != 1 || resp.Cookies()[0].Name != authCookie || resp.Cookies()[0].Secure ||
		resp.Header.Get("Strict-Transport-Security") != "" {
		t.Fatalf("%d %+v", resp.StatusCode, resp.Cookies())
	}
}

func TestExternalHostWarning(t *testing.T) {
	for hosts, want := range map[string]bool{"127.0.0.1:8095,localhost:8095": false, "[::1]:8095": false,
		"127.0.0.1,board.example": true, "10.0.0.5:8095": true, "*": true} {
		if got := ExternalHosts(ParseHosts(hosts)); got != want {
			t.Errorf("%q: %v", hosts, got)
		}
	}
	for _, c := range []struct {
		cfg  Config
		want bool
	}{{Config{}, true}, {Config{HTTPSOnly: true}, false}} {
		srv, _ := behindTLS(t, c.cfg)
		owner := mustLogin(t, srv, "owner", "owner-password-1")
		page := string(owner.want(t, "GET", "/settings/users", nil, 200))
		if got := strings.Contains(page, "data-plain-external"); got != c.want {
			t.Errorf("HTTPSOnly %v: предупреждение %v", c.cfg.HTTPSOnly, got)
		}
	}
}

// Ни один ответ REST и MCP не разрешает себя хранить — ни удачный, ни отказ.
func TestAPIResponsesAreNotStored(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	h, err := newEnrollingHandler(st, nil, Config{Token: testToken, AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	table := h.(interface{ appRoutes() []route }).appRoutes()
	param := regexp.MustCompile(`\{[a-zA-Z]+\}`)
	targets := []string{"POST /mcp", "GET /mcp", "GET /api/v1/ping", "GET /api/nosuch"}
	for _, r := range table {
		p := param.ReplaceAllString(r.Path, "1")
		targets = append(targets, r.Method+" "+apiV1+p, r.Method+" "+apiLegacy+legacyPath(p))
	}
	for _, target := range targets {
		method, path, _ := strings.Cut(target, " ")
		for _, auth := range []string{"Bearer " + testToken, ""} {
			body := "{}"
			if path == "/mcp" {
				body = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
			}
			r := httptest.NewRequest(method, path, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Accept", "application/json, text/event-stream")
			r.Header.Set("Authorization", auth)
			ctx, cancel := context.WithTimeout(r.Context(), time.Second)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r.WithContext(ctx))
			cancel()
			if got := w.Result().Header.Get("Cache-Control"); got != "no-store" {
				t.Errorf("%s (токен %v): %d Cache-Control %q", target, auth != "", w.Code, got)
			}
		}
	}
}

func sessionTimes(t *testing.T, st *store.Store) (created, expires time.Time) {
	t.Helper()
	var c, e string
	if err := st.DB.QueryRowContext(context.Background(), `SELECT created_at, expires_at FROM sessions`).Scan(&c, &e); err != nil {
		t.Fatal(err)
	}
	created, err := time.Parse(store.TimeLayout, c)
	if err != nil {
		t.Fatal(err)
	}
	if expires, err = time.Parse(store.TimeLayout, e); err != nil {
		t.Fatal(err)
	}
	return created, expires
}

func setSession(t *testing.T, st *store.Store, created, expires time.Time) {
	t.Helper()
	if _, err := st.DB.ExecContext(context.Background(), `UPDATE sessions SET created_at = ?, expires_at = ?`,
		created.UTC().Format(store.TimeLayout), expires.UTC().Format(store.TimeLayout)); err != nil {
		t.Fatal(err)
	}
}

func TestSessionIdleTimeout(t *testing.T) {
	srv, st := behindTLS(t, Config{})
	owner := mustLogin(t, srv, "owner", "owner-password-1")
	near := func(what string, got, want time.Time) {
		t.Helper()
		if d := got.Sub(want); d < -time.Minute || d > time.Minute {
			t.Errorf("%s: срок %v, ждали %v", what, got, want)
		}
	}
	_, exp := sessionTimes(t, st)
	near("новый вход", exp, time.Now().Add(service.SessionIdle))

	setSession(t, st, time.Now().Add(-5*24*time.Hour), time.Now().Add(time.Hour))
	owner.want(t, "GET", "/api/v1/ping", nil, 204)
	_, exp = sessionTimes(t, st)
	near("обращение продлевает", exp, time.Now().Add(service.SessionIdle))

	// Вход, открытый до появления срока простоя, живёт 30 дней: первое обращение ставит общий срок.
	setSession(t, st, time.Now().Add(-time.Hour), time.Now().Add(service.SessionTTL-time.Hour))
	owner.want(t, "GET", "/api/v1/ping", nil, 204)
	_, exp = sessionTimes(t, st)
	near("прежний вход", exp, time.Now().Add(service.SessionIdle))

	created := time.Now().Add(-service.SessionTTL + 24*time.Hour)
	setSession(t, st, created, time.Now().Add(2*time.Hour))
	owner.want(t, "GET", "/api/v1/ping", nil, 204)
	_, exp = sessionTimes(t, st)
	near("не дальше срока входа", exp, created.Add(service.SessionTTL))

	setSession(t, st, time.Now().Add(-8*24*time.Hour), time.Now().Add(-time.Minute))
	owner.want(t, "GET", "/api/v1/ping", nil, 401)
}

func TestPasswordChangeRevokesTokens(t *testing.T) {
	srv, _ := usersServer(t)
	owner := mustLogin(t, srv, "owner", "owner-password-1")
	var u service.UserDTO
	json.Unmarshal(owner.want(t, "POST", "/api/v1/users", map[string]any{"username": "dana", "password": "dana-pw-1"}, 201), &u)
	reset := fmt.Sprintf("/api/v1/users/%d/password", u.ID)
	use := func(token string) int {
		code, _ := withToken(t, srv, token, "GET", "/api/v1/meta", nil)
		return code
	}

	kept := issueToken(t, owner, u.ID)
	owner.want(t, "POST", reset, map[string]any{"password": "dana-pw-2", "revoke_tokens": false}, 200)
	if c := use(kept.Token); c != 200 {
		t.Errorf("токен при отказе от отзыва: %d", c)
	}
	owner.want(t, "POST", reset, map[string]any{"password": "dana-pw-3"}, 200)
	if c := use(kept.Token); c != 401 {
		t.Errorf("токен после сброса пароля: %d", c)
	}

	own := issueToken(t, owner, u.ID)
	dana := mustLogin(t, srv, "dana", "dana-pw-3")
	dana.want(t, "POST", "/api/v1/account/password", map[string]any{"current": "dana-pw-3", "password": "dana-pw-4"}, 200)
	if c := use(own.Token); c != 401 {
		t.Errorf("токен после смены своего пароля: %d", c)
	}
}

func TestAdminPasswordLength(t *testing.T) {
	srv, _ := usersServer(t)
	owner := mustLogin(t, srv, "owner", "owner-password-1")
	owner.want(t, "POST", "/api/v1/users", map[string]any{"username": "root", "password": "elevenchars", "role": "admin"}, 400)
	owner.want(t, "POST", "/api/v1/users", map[string]any{"username": "root", "password": "twelve-chars", "role": "admin"}, 201)
	owner.want(t, "POST", "/api/v1/users", map[string]any{"username": "plain", "password": "eight-ch"}, 201)
	owner.want(t, "POST", "/api/v1/account/password", map[string]any{"current": "owner-password-1", "password": "elevenchars"}, 400)
}
