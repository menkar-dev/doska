package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// fakeTicket — второй провайдер формы: пропуск «ticket-<логин>» в поле ticket.
type fakeTicket struct{}

func (fakeTicket) Name() string { return "ticket" }

func (fakeTicket) Authenticate(r *http.Request) (*Identity, error) {
	t := r.PostFormValue("ticket")
	if t == "" {
		return nil, nil
	}
	sub, ok := strings.CutPrefix(t, "ticket-")
	if !ok {
		return nil, errBadLogin
	}
	return &Identity{Provider: "ticket", Subject: sub}, nil
}

// fakeRedirect — провайдер с внешней страницей: возврат на /login/fake/callback?sub=<логин>.
type fakeRedirect struct{ fakeTicket }

func (fakeRedirect) Name() string { return "fake" }

func (fakeRedirect) Routes(mux *http.ServeMux, done func(http.ResponseWriter, *http.Request, *Identity)) {
	mux.HandleFunc("GET /login/fake/callback", func(w http.ResponseWriter, r *http.Request) {
		done(w, r, &Identity{Provider: "fake", Subject: r.URL.Query().Get("sub")})
	})
}

func providerServer(t *testing.T, cfg Config) (*httptest.Server, *store.Store) {
	t.Helper()
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := st.CreateProject(ctx, store.ProjectInput{Key: "lab", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPassword(ctx, store.OwnerUser, "owner-password-1"); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"alice", "erin"} {
		u, err := st.CreateUser(ctx, store.UserInput{Username: n, Password: n + "-password-1"})
		if err != nil {
			t.Fatal(err)
		}
		if err := st.SetMember(ctx, "lab", u.ID, store.RoleEditor); err != nil {
			t.Fatal(err)
		}
	}
	cfg.AllowedHosts, cfg.Token = []string{"*"}, usersToken
	h, err := newTestHandler(st, nil, cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })
	return srv, st
}

func noRedirect() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func authCookieOf(resp *http.Response) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == authCookie && c.Value != "" {
			return c
		}
	}
	return nil
}

// Интерфейс автора не шлёт: подпись каждой записи — от сессии своего браузера.
func TestTwoBrowsersEditsAttributedToEach(t *testing.T) {
	srv, st := providerServer(t, Config{})
	ctx := context.Background()
	alice := mustLogin(t, srv, "alice", "alice-password-1")
	erin := mustLogin(t, srv, "erin", "erin-password-1")
	owner := mustLogin(t, srv, "owner", "owner-password-1")
	for _, s := range []struct {
		who  *sess
		want string
	}{{alice, "alice"}, {erin, "erin"}, {owner, store.Owner()}} {
		var task service.TaskDTO
		json.Unmarshal(s.who.want(t, "POST", "/api/tasks", map[string]any{"title": "от " + s.want, "project": "lab"}, 201), &task)
		s.who.want(t, "POST", "/api/v1/issues/"+jsonID(task.ID)+"/comments", map[string]any{"text": "заметка"}, 201)
		det, err := st.Detail(ctx, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(det.Log) == 0 {
			t.Fatalf("%s: пустой журнал", s.want)
		}
		for _, e := range det.Log {
			if e.Author != s.want {
				t.Errorf("запись %q подписана %q, ждали %q", e.Kind, e.Author, s.want)
			}
		}
	}
}

func jsonID(id int64) string { b, _ := json.Marshal(id); return string(b) }

// Вход открывает новую сессию и закрывает прежнюю cookie этого браузера.
func TestLoginRotatesSession(t *testing.T) {
	srv, _ := providerServer(t, Config{})
	first := mustLogin(t, srv, "alice", "alice-password-1")
	req, _ := http.NewRequest("POST", srv.URL+"/login", strings.NewReader(url.Values{"username": {"alice"}, "password": {"alice-password-1"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(first.cookie)
	resp, err := noRedirect().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	ck := authCookieOf(resp)
	if ck == nil || ck.Value == first.cookie.Value {
		t.Fatalf("новой cookie нет или она та же: %v", ck)
	}
	if !ck.HttpOnly || ck.SameSite != http.SameSiteStrictMode {
		t.Errorf("флаги cookie: %+v", ck)
	}
	first.want(t, "GET", "/api/meta", nil, 401)
	(&sess{srv, ck}).want(t, "GET", "/api/meta", nil, 200)
}

// Неизвестный логин и неверный пароль неотличимы; неудачи тратят лимит, и после него не пускает даже верный пароль.
func TestLoginUniformErrorAndLimiter(t *testing.T) {
	srv, _ := providerServer(t, Config{Limiter: NewLimiter(3, time.Hour)})
	post := func(user, pw string) (int, string) {
		resp, err := noRedirect().PostForm(srv.URL+"/login", url.Values{"username": {user}, "password": {pw}})
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	c1, b1 := post("nobody", "whatever-123")
	c2, b2 := post("alice", "wrong-password")
	if c1 != 401 || c2 != 401 || b1 != b2 {
		t.Errorf("ответы различаются: %d/%d, тела равны: %v", c1, c2, b1 == b2)
	}
	post("alice", "wrong-again")
	if c, _ := post("alice", "alice-password-1"); c != http.StatusTooManyRequests {
		t.Errorf("после трёх неудач: %d, ждали 429", c)
	}
}

func TestEqualSecretConstantTimeShape(t *testing.T) {
	for _, c := range []struct {
		got, want string
		ok        bool
	}{{"abc", "abc", true}, {"abc", "abd", false}, {"ab", "abc", false}, {"", "", false}, {"abc", "", false}} {
		if equalSecret(c.got, c.want) != c.ok {
			t.Errorf("equalSecret(%q,%q) != %v", c.got, c.want, c.ok)
		}
	}
}

// CSRF как прежде: чужой сайт не отправляет форму входа и не пишет cookie вошедшего.
func TestLoginCSRFUnchanged(t *testing.T) {
	srv, _ := providerServer(t, Config{})
	alice := mustLogin(t, srv, "alice", "alice-password-1")
	req, _ := http.NewRequest("POST", srv.URL+"/login", strings.NewReader("username=alice&password=alice-password-1"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	resp, err := noRedirect().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 || authCookieOf(resp) != nil {
		t.Errorf("вход с чужого сайта: %d", resp.StatusCode)
	}
	req, _ = http.NewRequest("POST", srv.URL+"/api/tasks", strings.NewReader(`{"title":"x","project":"lab"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.AddCookie(alice.cookie)
	resp, err = noRedirect().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Errorf("запись с чужого сайта по cookie: %d", resp.StatusCode)
	}
}

// Второй провайдер подключается конфигурацией: обработчики не меняются, сессию открывает доска.
func TestFakeProvidersPlugIn(t *testing.T) {
	srv, st := providerServer(t, Config{Providers: []IdentityProvider{fakeTicket{}, fakeRedirect{}}})
	resp, err := noRedirect().PostForm(srv.URL+"/login", url.Values{"ticket": {"ticket-erin"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	ck := authCookieOf(resp)
	if ck == nil {
		t.Fatalf("вход пропуском: %d", resp.StatusCode)
	}
	var task service.TaskDTO
	json.Unmarshal((&sess{srv, ck}).want(t, "POST", "/api/tasks", map[string]any{"title": "по пропуску", "project": "lab"}, 201), &task)
	det, _ := st.Detail(context.Background(), task.ID)
	if len(det.Log) == 0 || det.Log[0].Author != "erin" {
		t.Errorf("подпись записи по пропуску: %+v", det.Log)
	}
	if resp, _ := noRedirect().PostForm(srv.URL+"/login", url.Values{"ticket": {"forged"}}); resp.StatusCode != 401 {
		t.Errorf("поддельный пропуск: %d", resp.StatusCode)
	}

	resp, err = noRedirect().Get(srv.URL + "/login/fake/callback?sub=alice")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if ck = authCookieOf(resp); ck == nil {
		t.Fatalf("возврат внешнего входа: %d", resp.StatusCode)
	}
	(&sess{srv, ck}).want(t, "GET", "/api/meta", nil, 200)

	// Отключённого провайдер не впускает, и его живая сессия гаснет.
	a, _ := st.UserByName(context.Background(), "alice")
	yes := true
	if _, err := st.UpdateUser(context.Background(), a.ID, store.UserPatch{Disabled: &yes}); err != nil {
		t.Fatal(err)
	}
	(&sess{srv, ck}).want(t, "GET", "/api/meta", nil, 401)
	resp, _ = noRedirect().Get(srv.URL + "/login/fake/callback?sub=alice")
	resp.Body.Close()
	if resp.StatusCode != 401 || authCookieOf(resp) != nil {
		t.Errorf("отключённый вошёл через провайдер: %d", resp.StatusCode)
	}
	// Логина нет в справочнике — входа нет.
	resp, _ = noRedirect().Get(srv.URL + "/login/fake/callback?sub=nobody")
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Errorf("неизвестный вошёл: %d", resp.StatusCode)
	}
}

// Без токена (loopback) запись браузера без подписи — владелец, а скрипта — по-прежнему «api».
func TestOpenModeBrowserWriteSignedByOwner(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateProject(context.Background(), store.ProjectInput{Key: "lab", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	h, _ := newTestHandler(st, nil, Config{AllowedHosts: []string{"*"}})
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })
	for _, c := range []struct{ site, want string }{{"same-origin", store.Owner()}, {"", "api"}} {
		req, _ := http.NewRequest("POST", srv.URL+"/api/tasks", strings.NewReader(`{"title":"x","project":"lab"}`))
		req.Header.Set("Content-Type", "application/json")
		if c.site != "" {
			req.Header.Set("Sec-Fetch-Site", c.site)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var task service.TaskDTO
		json.NewDecoder(resp.Body).Decode(&task)
		resp.Body.Close()
		if resp.StatusCode != 201 {
			t.Fatalf("Sec-Fetch-Site=%q: создание %d", c.site, resp.StatusCode)
		}
		det, err := st.Detail(context.Background(), task.ID)
		if err != nil || len(det.Log) == 0 || det.Log[0].Author != c.want {
			t.Errorf("Sec-Fetch-Site=%q: %d, журнал %+v, ждали %q", c.site, resp.StatusCode, det.Log, c.want)
		}
	}
}
