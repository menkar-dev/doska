package web

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// Пользователи, пароли, участники проектов и уведомления по REST и MCP: удачи и отказы по каждому решению
// на en и ru, дамп таблиц и счётчики сессий — байт в байт. Пароли и хэши в эталон не попадают: тест это проверяет.
// Обновить эталон: UPDATE_GOLDEN=1 go test ./internal/web -run 'TestUsersCorpus|TestUsersRightsCorpus|TestNotifyCorpus' (на SQLite и с -tags pg).

// Выдуманные пароли корпуса: ни один не должен встретиться в ответах и эталонах.
var corpusPasswords = []string{"corpus-pass-alice-1", "corpus-pass-bob-22", "corpus-pass-new-333", "corpus-pass-own-4444", "corpus-pass-owner-5", "owner-password-1"}

func noSecrets(t *testing.T, res string) {
	t.Helper()
	for _, pw := range corpusPasswords {
		if strings.Contains(res, pw) {
			t.Fatalf("пароль %q попал в ответы", pw)
		}
	}
	for _, mark := range []string{"$2a$", "$2b$", "pw_hash"} {
		if strings.Contains(res, mark) {
			t.Fatalf("хэш или его колонка (%s) попали в ответы", mark)
		}
	}
}

// dumpUsers — таблицы пользователей без хэша: только есть ли он; сессии — счётчиком (идентификаторы случайны).
func dumpUsers(t *testing.T, db *sql.DB, out *strings.Builder) {
	t.Helper()
	q := func(title, query string) {
		rows, err := db.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		cols, _ := rows.Columns()
		fmt.Fprintf(out, "== %s (%s)\n", title, strings.Join(cols, ", "))
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			parts := make([]string, len(cols))
			for i, v := range vals {
				if bs, ok := v.([]byte); ok {
					v = string(bs)
				}
				parts[i] = fmt.Sprintf("%v", v)
			}
			out.WriteString(strings.Join(parts, " | ") + "\n")
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	q("users", `SELECT id, username, name, role, disabled_at, pw_hash <> '' AS has_password, created_at FROM users ORDER BY id`)
	q("sessions", `SELECT user_id, COUNT(*) FROM sessions GROUP BY user_id ORDER BY user_id`)
	q("project_members", `SELECT project, user_id, role FROM project_members ORDER BY project, user_id`)
	q("audit", `SELECT * FROM audit WHERE author <> 'миграция' ORDER BY id`)
}

func TestUsersCorpus(t *testing.T) {
	st, err := store.OpenMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	st.Now = func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) }
	fixOwnerStamp(t, st)
	h0, err := newEnrollingHandler(st, nil, Config{AllowedHosts: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	h := &adm{t: t, srv: httptest.NewServer(h0), st: st}
	t.Cleanup(func() { h.srv.Close(); st.Close() })
	ctx := t.Context()
	for _, k := range []string{"infra", "web"} {
		if _, err := st.CreateProject(ctx, store.ProjectInput{Key: k, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.EnsureOwner(ctx); err != nil {
		t.Fatal(err)
	}
	// Имя, под которым уже пишет агент, занять учётной записью нельзя.
	h.task("infra", "Задача агента", nil)
	sessions := func(label string) {
		var n int
		if err := st.DB.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&h.out, "## sessions %s: %d\n", label, n)
	}
	login := func(user, pw string) int64 {
		u, err := st.Authenticate(ctx, user, pw)
		if err != nil {
			t.Fatalf("вход %s: %v", user, err)
		}
		if _, err := st.CreateSession(ctx, u.ID, st.Now(), st.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	canLogin := func(label, user, pw string) {
		_, err := st.Authenticate(ctx, user, pw)
		fmt.Fprintf(&h.out, "## authenticate %s: %v\n", label, err == nil)
	}

	// Создание.
	u := func(extra map[string]any) map[string]any {
		b := map[string]any{"password": corpusPasswords[0]}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}
	h.both("create bad username", "POST", "/api/users", u(map[string]any{"username": "Bad Name"}))
	h.both("create short username", "POST", "/api/users", u(map[string]any{"username": "a"}))
	h.both("create empty username", "POST", "/api/users", u(nil))
	h.both("create bad role", "POST", "/api/users", u(map[string]any{"username": "alice", "role": "root"}))
	h.both("create short password", "POST", "/api/users", map[string]any{"username": "alice", "password": "short"})
	h.both("create long password", "POST", "/api/users", map[string]any{"username": "alice", "password": strings.Repeat("p", 73)})
	h.both("create no password", "POST", "/api/users", map[string]any{"username": "alice"})
	h.both("create agent name", "POST", "/api/users", u(map[string]any{"username": "claude-dev"}))
	alice := h.id(h.one("create alice", "POST", "/api/users", u(map[string]any{"username": " Alice ", "name": "  Алиса  "})))
	h.both("create exists", "POST", "/api/users", u(map[string]any{"username": "alice"}))
	h.both("create exists case", "POST", "/api/users", u(map[string]any{"username": "ALICE"}))
	bob := h.id(h.one("create bob admin", "POST", "/api/users", map[string]any{"username": "bob", "password": corpusPasswords[1], "role": "admin"}))
	carol := h.id(h.one("create carol", "POST", "/api/users", u(map[string]any{"username": "carol", "role": "member"})))
	h.both("users list", "GET", "/api/users", nil)

	// Правка: роль, имя, отключение, последний администратор.
	ap := func(id int64) string { return fmt.Sprintf("/api/users/%d", id) }
	h.both("update unknown", "PATCH", ap(999), map[string]any{"name": "x"})
	h.both("update bad role", "PATCH", ap(alice), map[string]any{"role": "root"})
	h.both("update bad id", "PATCH", "/api/users/x", map[string]any{"name": "x"})
	h.one("update rename", "PATCH", ap(carol), map[string]any{"name": "  Кэрол  "})
	h.one("update promote", "PATCH", ap(carol), map[string]any{"role": "admin"})
	h.one("update demote", "PATCH", ap(carol), map[string]any{"role": "member"})
	h.one("update nothing", "PATCH", ap(carol), map[string]any{})
	owner, err := st.UserByName(ctx, store.OwnerUser)
	if err != nil {
		t.Fatal(err)
	}
	h.one("demote bob", "PATCH", ap(bob), map[string]any{"role": "member"})
	h.both("last admin demote", "PATCH", ap(owner.ID), map[string]any{"role": "member"})
	h.both("last admin disable", "PATCH", ap(owner.ID), map[string]any{"disabled": true})
	h.both("last admin both", "PATCH", ap(owner.ID), map[string]any{"role": "member", "disabled": true})
	h.one("promote bob", "PATCH", ap(bob), map[string]any{"role": "admin"})
	h.one("demote owner while bob admin", "PATCH", ap(owner.ID), map[string]any{"role": "member"})
	h.both("last admin after swap", "PATCH", ap(bob), map[string]any{"disabled": true})
	h.one("promote owner back", "PATCH", ap(owner.ID), map[string]any{"role": "admin"})
	h.one("disable bob", "PATCH", ap(bob), map[string]any{"disabled": true})
	h.one("disable bob again", "PATCH", ap(bob), map[string]any{"disabled": true, "role": "member"})
	h.one("enable bob", "PATCH", ap(bob), map[string]any{"disabled": false, "role": "admin"})

	// Отключение гасит сессии; смена пароля тоже.
	login("alice", corpusPasswords[0])
	login("alice", corpusPasswords[0])
	login("bob", corpusPasswords[1])
	sessions("before disable")
	h.one("disable alice", "PATCH", ap(alice), map[string]any{"disabled": true})
	sessions("after disable alice")
	canLogin("alice disabled", "alice", corpusPasswords[0])
	h.one("enable alice", "PATCH", ap(alice), map[string]any{"disabled": false})
	canLogin("alice enabled", "alice", corpusPasswords[0])

	pw := func(id int64) string { return ap(id) + "/password" }
	h.both("password unknown user", "POST", pw(999), map[string]any{"password": corpusPasswords[2]})
	h.both("password short", "POST", pw(bob), map[string]any{"password": "short"})
	h.both("password long", "POST", pw(bob), map[string]any{"password": strings.Repeat("p", 73)})
	h.both("password empty", "POST", pw(bob), map[string]any{})
	sessions("before password")
	h.one("password set", "POST", pw(bob), map[string]any{"password": corpusPasswords[2]})
	sessions("after password bob")
	canLogin("bob old password", "bob", corpusPasswords[1])
	canLogin("bob new password", "bob", corpusPasswords[2])
	h.one("password for disabled", "POST", pw(alice), map[string]any{"password": corpusPasswords[3]})
	canLogin("alice new password", "alice", corpusPasswords[3])
	h.both("own password no principal", "POST", "/api/account/password", map[string]any{"current": corpusPasswords[3], "password": corpusPasswords[4]})

	// Участники проектов.
	mp := func(key string) string { return "/api/projects/" + key + "/members" }
	h.both("members unknown project", "GET", mp("ghost"), nil)
	h.both("members empty", "GET", mp("infra"), nil)
	h.both("member bad role", "PUT", mp("infra"), map[string]any{"user_id": alice, "role": "admin"})
	h.both("member unknown project", "PUT", mp("ghost"), map[string]any{"user_id": alice, "role": "editor"})
	h.both("member unknown user", "PUT", mp("infra"), map[string]any{"user_id": 999, "role": "editor"})
	h.one("member editor", "PUT", mp("infra"), map[string]any{"user_id": alice, "role": "editor"})
	h.one("member viewer", "PUT", mp("infra"), map[string]any{"user_id": carol, "role": "viewer"})
	h.one("member change", "PUT", mp("infra"), map[string]any{"user_id": alice, "role": "viewer"})
	h.one("member other project", "PUT", mp("web"), map[string]any{"user_id": alice, "role": "editor"})
	h.one("member remove", "PUT", mp("web"), map[string]any{"user_id": alice, "role": ""})
	h.one("member remove absent", "PUT", mp("web"), map[string]any{"user_id": alice, "role": ""})
	h.both("members list", "GET", mp("infra"), nil)

	dumpUsers(t, st.DB, &h.out)
	res := h.out.String()
	noSecrets(t, res)
	compareAdminGolden(t, "users", stableStamps(res))
}

// Права: администратор по cookie, участник, общий токен агентов и свой пароль.
func TestUsersRightsCorpus(t *testing.T) {
	srv, st := usersServer(t, "infra")
	st.Now = func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC) }
	fixOwnerStamp(t, st)
	ctx := t.Context()
	ua, err := st.CreateUser(ctx, store.UserInput{Username: "alice", Password: corpusPasswords[0]})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(ctx, store.UserInput{Username: "bob", Password: corpusPasswords[1]}); err != nil {
		t.Fatal(err)
	}
	owner := mustLogin(t, srv, "owner", "owner-password-1")
	alice := mustLogin(t, srv, "alice", corpusPasswords[0])
	bobSess := mustLogin(t, srv, "bob", corpusPasswords[1])

	var out strings.Builder
	do := func(name string, s *sess, method, path string, body any) {
		t.Helper()
		for _, lang := range []string{"en", "ru"} {
			fmt.Fprintf(&out, "## %s [%s]\n", name, lang)
			code, raw := doLang(t, srv, s, lang, method, path, body)
			fmt.Fprintf(&out, "-- %s %s %d\n%s\n", method, path, code, raw)
		}
	}
	once := func(name string, s *sess, method, path string, body any) {
		t.Helper()
		fmt.Fprintf(&out, "## %s [en]\n", name)
		code, raw := doLang(t, srv, s, "en", method, path, body)
		fmt.Fprintf(&out, "-- %s %s %d\n%s\n", method, path, code, raw)
	}
	count := func(label string, id int64) {
		var n int
		if err := st.DB.QueryRow(`SELECT COUNT(*) FROM sessions WHERE user_id = ?`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&out, "## sessions %s: %d\n", label, n)
	}

	do("member lists users", alice, "GET", "/api/users", nil)
	do("member creates user", alice, "POST", "/api/users", map[string]any{"username": "eve", "password": corpusPasswords[0]})
	do("member updates user", alice, "PATCH", fmt.Sprintf("/api/users/%d", ua.ID), map[string]any{"role": "admin"})
	do("member sets password", alice, "POST", fmt.Sprintf("/api/users/%d/password", ua.ID), map[string]any{"password": corpusPasswords[2]})
	do("member lists members", alice, "GET", "/api/projects/infra/members", nil)
	do("member sets member", alice, "PUT", "/api/projects/infra/members", map[string]any{"user_id": ua.ID, "role": "editor"})
	for _, c := range []struct{ name, method, path string }{
		{"bearer lists users", "GET", "/api/users"},
		{"bearer creates user", "POST", "/api/users"},
		{"bearer members", "GET", "/api/projects/infra/members"},
	} {
		fmt.Fprintf(&out, "## %s\n", c.name)
		code, raw := asAgent(t, srv, c.method, c.path, map[string]any{"username": "eve", "password": corpusPasswords[0]})
		fmt.Fprintf(&out, "-- %s %s %d\n%s\n", c.method, c.path, code, raw)
	}

	// Свой пароль: чужой текущий, короткий, удачный; входы пользователя отзываются.
	count("alice before", ua.ID)
	do("own password wrong current", alice, "POST", "/api/account/password", map[string]any{"current": "corpus-wrong-pass-9", "password": corpusPasswords[2]})
	do("own password short", alice, "POST", "/api/account/password", map[string]any{"current": corpusPasswords[0], "password": "short"})
	do("own password long", alice, "POST", "/api/account/password", map[string]any{"current": corpusPasswords[0], "password": strings.Repeat("p", 73)})
	count("alice after refusals", ua.ID)
	once("own password ok", alice, "POST", "/api/account/password", map[string]any{"current": corpusPasswords[0], "password": corpusPasswords[2]})
	count("alice after change", ua.ID)
	_, code := loginAs(t, srv, "alice", corpusPasswords[0])
	fmt.Fprintf(&out, "## login old password: %d\n", code)
	if s, code := loginAs(t, srv, "alice", corpusPasswords[2]); s != nil {
		fmt.Fprintf(&out, "## login new password: %d\n", code)
	}
	do("other session unaffected", bobSess, "GET", "/api/users", nil)
	once("owner lists users", owner, "GET", "/api/users", nil)

	res := out.String()
	noSecrets(t, res)
	compareAdminGolden(t, "users_rights", stableStamps(res))
}

// doLang — запрос с cookie входа и языком, ответ как есть.
func doLang(t *testing.T, srv *httptest.Server, s *sess, lang, method, path string, body any) (int, []byte) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, srv.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(s.cookie)
	req.AddCookie(&http.Cookie{Name: langCookie, Value: lang})
	cl := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := cl.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

// fixOwnerStamp — владельца заводит OpenMem до того, как корпус зафиксировал часы.
func fixOwnerStamp(t *testing.T, st *store.Store) {
	t.Helper()
	if _, err := st.DB.Exec(`UPDATE users SET created_at = ? WHERE username = ?`, st.Stamp(), store.OwnerUser); err != nil {
		t.Fatal(err)
	}
}
