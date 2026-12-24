package web

import (
	"context"
	"encoding/json"
	"fmt"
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
	sub, ok := strings.CutPrefix(t, "ticket-")
	if !ok {
		return nil, errBadLogin
	}
	return &Identity{Provider: "ticket", Subject: sub}, nil
}

// fakeRedirect — провайдер с внешней страницей: возврат на /login/fake/callback?sub=<логин>.
type fakeRedirect struct{ fakeTicket }

func (fakeRedirect) Name() string { return "fake" }

func (fakeRedirect) OpenRoutes() []string { return []string{"GET /login/fake/callback"} }

func (fakeRedirect) Routes(mux Mux, done func(http.ResponseWriter, *http.Request, *Identity)) {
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
	h, err := newEnrollingHandler(st, nil, cfg)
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
	if !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode {
		t.Errorf("флаги cookie: %+v", ck)
	}
	first.want(t, "GET", "/api/meta", nil, 401)
	(&sess{srv, ck}).want(t, "GET", "/api/meta", nil, 200)
}

// Неизвестный логин и неверный пароль неотличимы; неудачи тратят лимит: дальше 429 на неверный пароль, верный проходит.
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
	if c, _ := post("alice", "wrong-once-more"); c != http.StatusTooManyRequests {
		t.Errorf("после трёх неудач: %d, ждали 429", c)
	}
	if c, _ := post("alice", "alice-password-1"); c != http.StatusSeeOther {
		t.Errorf("верный пароль после трёх неудач: %d", c)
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

func bindIdentity(t *testing.T, srv *httptest.Server, st *store.Store, login, provider, subject string) {
	t.Helper()
	u, err := st.UserByName(context.Background(), login)
	if err != nil {
		t.Fatal(err)
	}
	mustLogin(t, srv, "owner", "owner-password-1").want(t, "POST", fmt.Sprintf("/api/v1/users/%d/identities", u.ID),
		map[string]any{"provider": provider, "subject": subject}, 200)
}

// Провайдер, назвавший логин администратора, не входит; после явной привязки входит своим subject.
func TestAdminLoginNeedsBinding(t *testing.T) {
	srv, st := providerServer(t, Config{Providers: []IdentityProvider{fakeRedirect{}}})
	ctx := context.Background()
	root, err := st.CreateUser(ctx, store.UserInput{Username: "root", Password: "root-password-1", Role: service.RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	enter := func(sub string) int {
		resp, err := noRedirect().Get(srv.URL + "/login/fake/callback?sub=" + sub)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if (authCookieOf(resp) != nil) != (resp.StatusCode != 401) {
			t.Errorf("%s: %d и cookie расходятся", sub, resp.StatusCode)
		}
		return resp.StatusCode
	}
	if code := enter("root"); code != 401 {
		t.Fatalf("логин администратора без привязки: %d", code)
	}
	path := fmt.Sprintf("/api/v1/users/%d/identities", root.ID)
	owner := mustLogin(t, srv, "owner", "owner-password-1")
	// общий токен и участник привязок не видят и не заводят
	body := map[string]any{"provider": "fake", "subject": "ext-1"}
	if code, b := withToken(t, srv, usersToken, "POST", path, body); code != 403 {
		t.Errorf("привязка по токену: %d %s", code, b)
	}
	alice := mustLogin(t, srv, "alice", "alice-password-1")
	alice.want(t, "POST", path, body, 403)
	alice.want(t, "GET", path, nil, 403)
	owner.want(t, "POST", path, body, 200)
	if code := enter("ext-1"); code == 401 {
		t.Fatalf("с привязкой не вошёл")
	}
	if code := enter("root"); code != 401 {
		t.Errorf("по логину после привязки: %d", code)
	}
	list := string(owner.want(t, "GET", path, nil, 200))
	if !strings.Contains(list, `"builtin"`) || !strings.Contains(list, `"ext-1"`) {
		t.Errorf("привязки: %s", list)
	}
	other, _ := st.UserByName(ctx, "erin")
	owner.want(t, "POST", fmt.Sprintf("/api/v1/users/%d/identities", other.ID), body, 409)
	ownerRow, _ := st.UserByName(ctx, store.OwnerUser)
	owner.want(t, "POST", fmt.Sprintf("/api/v1/users/%d/identities", ownerRow.ID), map[string]any{"provider": "fake", "subject": "o"}, 400)
	owner.want(t, "DELETE", path+"?provider=fake&subject=ext-1", nil, 200)
	if code := enter("ext-1"); code != 401 {
		t.Errorf("после снятия вошёл: %d", code)
	}
}

// Второй провайдер подключается конфигурацией: обработчики не меняются, сессию открывает доска.
func TestFakeProvidersPlugIn(t *testing.T) {
	srv, st := providerServer(t, Config{Providers: []IdentityProvider{fakeTicket{}, fakeRedirect{}}})
	// Без привязки чужой провайдер не входит, даже назвав существующий логин.
	for _, path := range []string{"/login/fake/callback?sub=alice", "/login/fake/callback?sub=erin"} {
		resp, _ := noRedirect().Get(srv.URL + path)
		resp.Body.Close()
		if resp.StatusCode != 401 || authCookieOf(resp) != nil {
			t.Errorf("без привязки вошёл: %s %d", path, resp.StatusCode)
		}
	}
	bindIdentity(t, srv, st, "erin", "ticket", "erin")
	bindIdentity(t, srv, st, "alice", "fake", "alice")
	resp, err := noRedirect().PostForm(srv.URL+"/login", url.Values{"provider": {"ticket"}, "ticket": {"ticket-erin"}})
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
	if resp, _ := noRedirect().PostForm(srv.URL+"/login", url.Values{"provider": {"ticket"}, "ticket": {"forged"}}); resp.StatusCode != 401 {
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
	// Чужой провайдер не называет владельца, ни возвратом, ни формой.
	resp, _ = noRedirect().Get(srv.URL + "/login/fake/callback?sub=owner")
	resp.Body.Close()
	if resp.StatusCode != 401 || authCookieOf(resp) != nil {
		t.Errorf("владелец через чужой провайдер: %d", resp.StatusCode)
	}
	resp, _ = noRedirect().PostForm(srv.URL+"/login", url.Values{"provider": {"ticket"}, "ticket": {"ticket-owner"}})
	resp.Body.Close()
	if resp.StatusCode != 401 || authCookieOf(resp) != nil {
		t.Errorf("владелец через пропуск: %d", resp.StatusCode)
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
	h, _ := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}})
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

// fakeLDAP — второй провайдер логина и пароля: свои пароли, логины из справочника доски.
type fakeLDAP struct{}

func (fakeLDAP) Name() string { return "ldap" }

func (fakeLDAP) Authenticate(r *http.Request) (*Identity, error) {
	u, pw := r.PostFormValue("username"), r.PostFormValue("password")
	if pw != "ldap-"+u {
		return nil, errBadLogin
	}
	return &Identity{Subject: u}, nil
}

// Два провайдера логина и пароля: форма называет провайдера, без имени — встроенный.
func TestTwoPasswordProviders(t *testing.T) {
	srv, st := providerServer(t, Config{Providers: []IdentityProvider{fakeLDAP{}}})
	bindIdentity(t, srv, st, "alice", "ldap", "alice")
	try := func(v url.Values) bool {
		resp, err := noRedirect().PostForm(srv.URL+"/login", v)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return authCookieOf(resp) != nil
	}
	if !try(url.Values{"provider": {"ldap"}, "username": {"alice"}, "password": {"ldap-alice"}}) {
		t.Error("вход через ldap")
	}
	if try(url.Values{"username": {"alice"}, "password": {"ldap-alice"}}) {
		t.Error("пароль ldap принят встроенным провайдером")
	}
	if !try(url.Values{"username": {"alice"}, "password": {"alice-password-1"}}) {
		t.Error("встроенный вход без имени провайдера")
	}
	if try(url.Values{"provider": {"ldap"}, "username": {"alice"}, "password": {"alice-password-1"}}) {
		t.Error("встроенный пароль принят ldap")
	}
	if try(url.Values{"provider": {"ldap"}, "username": {"owner"}, "password": {"ldap-owner"}}) {
		t.Error("ldap назвал владельца")
	}
	if try(url.Values{"provider": {"nope"}, "username": {"alice"}, "password": {"alice-password-1"}}) {
		t.Error("неизвестный провайдер впустил")
	}
}

func TestProviderNamesChecked(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, ps := range [][]IdentityProvider{{namedProvider("builtin")}, {namedProvider("legacy")}, {namedProvider("")}, {fakeLDAP{}, fakeLDAP{}}} {
		if _, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}, Token: usersToken, Providers: ps}); err == nil {
			t.Errorf("провайдеры %v приняты", ps)
		}
	}
}

type namedProvider string

func (n namedProvider) Name() string                                { return string(n) }
func (namedProvider) Authenticate(*http.Request) (*Identity, error) { return nil, errBadLogin }

// Перебор одного логина с многих адресов упирается в ведро логина, хотя ведро каждого адреса полно.
func TestLoginLimitAcrossAddresses(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.CreateUser(context.Background(), store.UserInput{Username: "alice", Password: "alice-password-1"}); err != nil {
		t.Fatal(err)
	}
	h, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}, Token: usersToken, Limiter: NewLimiter(2, time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	post := func(ip, pw string) int {
		r := httptest.NewRequest("POST", "/login", strings.NewReader(url.Values{"username": {"alice"}, "password": {pw}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.RemoteAddr = ip + ":1234"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for i := 0; i < 2*loginBurstFactor; i++ {
		if c := post("10.0.0."+jsonID(int64(i+1)), "wrong-password"); c != 401 {
			t.Fatalf("попытка %d: %d", i, c)
		}
	}
	if c := post("10.0.1.1", "wrong-password"); c != http.StatusTooManyRequests {
		t.Errorf("после перебора с многих адресов: %d, ждали 429", c)
	}
	if c := post("10.0.1.2", "alice-password-1"); c != http.StatusSeeOther {
		t.Errorf("верный пароль после перебора с многих адресов: %d", c)
	}
}
