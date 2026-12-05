package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func init() { bcryptCost = bcrypt.MinCost }

const usersToken = "users-test-token-0123456789"

// usersServer — доска с токеном и владельцем с паролем; projects заводятся сразу.
func usersServer(t *testing.T, projects ...string) (*httptest.Server, *Store) {
	t.Helper()
	st, err := openMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, p := range projects {
		if _, err := st.CreateProject(ctx, ProjectInput{Key: p, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetPassword(ctx, ownerUser, "owner-password-1"); err != nil {
		t.Fatal(err)
	}
	h, err := newHandler(st, nil, Config{AllowedHosts: []string{"*"}, Token: usersToken})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(func() { srv.Close(); st.Close() })
	return srv, st
}

type sess struct {
	srv    *httptest.Server
	cookie *http.Cookie
}

// loginAs входит формой; пустой результат — отказ.
func loginAs(t *testing.T, srv *httptest.Server, user, pw string) (*sess, int) {
	t.Helper()
	cl := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := cl.PostForm(srv.URL+"/login", url.Values{"username": {user}, "password": {pw}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	for _, c := range resp.Cookies() {
		if c.Name == authCookie && c.Value != "" {
			return &sess{srv, c}, resp.StatusCode
		}
	}
	return nil, resp.StatusCode
}

func mustLogin(t *testing.T, srv *httptest.Server, user, pw string) *sess {
	t.Helper()
	s, code := loginAs(t, srv, user, pw)
	if s == nil {
		t.Fatalf("вход %s: %d", user, code)
	}
	return s
}

func (s *sess) do(t *testing.T, method, path string, body any) (int, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, s.srv.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(s.cookie)
	cl := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := cl.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

func (s *sess) want(t *testing.T, method, path string, body any, code int) []byte {
	t.Helper()
	got, out := s.do(t, method, path, body)
	if got != code {
		t.Fatalf("%s %s: %d, ждали %d: %s", method, path, got, code, out)
	}
	return out
}

func asAgent(t *testing.T, srv *httptest.Server, method, path string, body any) (int, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, srv.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+usersToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

func TestUserStoreRules(t *testing.T) {
	st, err := openMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if _, err := st.CreateUser(ctx, UserInput{Username: "Alice", Password: "short"}); err == nil {
		t.Error("короткий пароль принят")
	}
	if _, err := st.CreateUser(ctx, UserInput{Username: "bad name", Password: "long-enough-pw"}); err == nil {
		t.Error("логин с пробелом принят")
	}
	if _, err := st.CreateUser(ctx, UserInput{Username: "x", Password: "long-enough-pw"}); err == nil {
		t.Error("логин из одной буквы принят")
	}
	a, err := st.CreateUser(ctx, UserInput{Username: "Alice", Name: "Alice A", Password: "long-enough-pw"})
	if err != nil || a.Username != "alice" || a.Role != roleMember || !a.HasPassword {
		t.Fatalf("создан %+v, %v", a, err)
	}
	if _, err := st.CreateUser(ctx, UserInput{Username: "ALICE", Password: "long-enough-pw"}); err == nil {
		t.Error("дубль логина без учёта регистра принят")
	}
	if _, err := st.Authenticate(ctx, "alice", "wrong-password"); err == nil {
		t.Error("неверный пароль принят")
	}
	if u, err := st.Authenticate(ctx, " ALICE ", "long-enough-pw"); err != nil || u.ID != a.ID {
		t.Errorf("вход: %v", err)
	}
	// owner без пароля войти паролем не может.
	if _, err := st.Authenticate(ctx, ownerUser, ""); err == nil {
		t.Error("вход в owner без пароля")
	}
	// Единственного администратора нельзя ни отключить, ни понизить.
	o, _ := st.UserByName(ctx, ownerUser)
	yes, member := true, roleMember
	if _, err := st.UpdateUser(ctx, o.ID, UserPatch{Disabled: &yes}); err == nil {
		t.Error("последний администратор отключён")
	}
	if _, err := st.UpdateUser(ctx, o.ID, UserPatch{Role: &member}); err == nil {
		t.Error("последний администратор понижен")
	}
	if _, err := st.UpdateUser(ctx, a.ID, UserPatch{Disabled: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Authenticate(ctx, "alice", "long-enough-pw"); err == nil {
		t.Error("отключённый вошёл")
	}
	// Пароль owner из окружения ставится один раз.
	if set, err := st.SeedOwnerPassword(ctx, "env-password-1"); err != nil || !set {
		t.Fatalf("seed: %v %v", set, err)
	}
	if set, _ := st.SeedOwnerPassword(ctx, "env-password-2"); set {
		t.Error("пароль из окружения затёр существующий")
	}
	if _, err := st.Authenticate(ctx, ownerUser, "env-password-1"); err != nil {
		t.Errorf("owner не входит: %v", err)
	}
}

func TestLoginFlow(t *testing.T) {
	srv, st := usersServer(t, "infra")
	ctx := context.Background()
	if _, err := st.CreateUser(ctx, UserInput{Username: "bob", Password: "bobs-password-1"}); err != nil {
		t.Fatal(err)
	}
	if s, code := loginAs(t, srv, "bob", "wrong"); s != nil || code != http.StatusUnauthorized {
		t.Errorf("неверный пароль: %d", code)
	}
	if s, _ := loginAs(t, srv, "nobody", "whatever-1234"); s != nil {
		t.Error("несуществующий пользователь вошёл")
	}
	// Токен сервиса как пароль не работает, когда у owner есть пароль.
	if s, _ := loginAs(t, srv, "", usersToken); s != nil {
		t.Error("токен пустил в интерфейс при заданном пароле owner")
	}
	bob := mustLogin(t, srv, "bob", "bobs-password-1")
	bob.want(t, "GET", "/api/meta", nil, 200)
	// Отключение отзывает живую сессию.
	b, _ := st.UserByName(ctx, "bob")
	yes := true
	if _, err := st.UpdateUser(ctx, b.ID, UserPatch{Disabled: &yes}); err != nil {
		t.Fatal(err)
	}
	bob.want(t, "GET", "/api/meta", nil, 401)
	if s, _ := loginAs(t, srv, "bob", "bobs-password-1"); s != nil {
		t.Error("отключённый вошёл")
	}
}

func TestBootstrapLoginByTokenUntilPasswordSet(t *testing.T) {
	st, err := openMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	h, _ := newHandler(st, nil, Config{AllowedHosts: []string{"*"}, Token: usersToken})
	srv := httptest.NewServer(h)
	defer srv.Close()
	defer st.Close()
	mustLogin(t, srv, "", usersToken)
	if err := st.SetPassword(context.Background(), ownerUser, "owner-password-1"); err != nil {
		t.Fatal(err)
	}
	if s, _ := loginAs(t, srv, "", usersToken); s != nil {
		t.Error("токен пустил после установки пароля")
	}
}

func TestTokenCannotSignAsUser(t *testing.T) {
	srv, st := usersServer(t, "infra")
	if _, err := st.CreateUser(context.Background(), UserInput{Username: "carol", Password: "carols-password-1"}); err != nil {
		t.Fatal(err)
	}
	code, _ := asAgent(t, srv, "POST", "/api/tasks?author=carol", map[string]any{"title": "x", "project": "infra"})
	if code != 403 {
		t.Errorf("REST под именем пользователя: %d", code)
	}
	code, _ = asAgent(t, srv, "POST", "/api/tasks?author=Carol", map[string]any{"title": "x", "project": "infra"})
	if code != 403 {
		t.Errorf("REST, другой регистр: %d", code)
	}
	code, _ = asAgent(t, srv, "POST", "/api/tasks", map[string]any{"title": "x", "project": "infra", "author": "carol"})
	if code != 403 {
		t.Errorf("REST, автор в теле: %d", code)
	}
	code, _ = asAgent(t, srv, "POST", "/api/tasks", map[string]any{"title": "x", "project": "infra", "author": "claude-dev"})
	if code != 201 {
		t.Errorf("агент с собственным именем: %d", code)
	}
	code, out := asAgent(t, srv, "POST", "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "create_task", "arguments": map[string]any{"author": "carol", "title": "x"}}})
	if code != 403 || !strings.Contains(string(out), "own name") {
		t.Errorf("MCP под именем пользователя: %d %s", code, out)
	}
}

func TestUIWriteIsSignedWithUsername(t *testing.T) {
	srv, st := usersServer(t, "infra")
	ctx := context.Background()
	d, _ := st.CreateUser(ctx, UserInput{Username: "dave", Password: "daves-password-1"})
	if err := st.SetMember(ctx, "infra", d.ID, roleEditor); err != nil {
		t.Fatal(err)
	}
	dave := mustLogin(t, srv, "dave", "daves-password-1")
	var task Task
	json.Unmarshal(dave.want(t, "POST", "/api/tasks", map[string]any{"title": "from dave", "project": "infra"}, 201), &task)
	det, err := st.Detail(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range det.Log {
		if e.Author == "dave" {
			found = true
		}
		if e.Author == owner {
			t.Errorf("запись подписана владельцем: %+v", e)
		}
	}
	if !found {
		t.Errorf("нет записей от dave: %+v", det.Log)
	}
	// Чужое имя в теле расходится с именем вошедшего.
	dave.want(t, "POST", "/api/tasks", map[string]any{"title": "x", "project": "infra", "author": "carol"}, 400)
}
