package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
)

// Страницы пользователей, прав и участников. Имена и пароли выдуманные.

func newUser(t *testing.T, admin *sess, name string) (service.UserDTO, *sess) {
	t.Helper()
	var u service.UserDTO
	json.Unmarshal(admin.want(t, "POST", "/api/v1/users", map[string]any{"username": name, "password": name + "-password-1"}, 201), &u)
	return u, mustLogin(t, admin.srv, name, name+"-password-1")
}

func newAgent(t *testing.T, admin *sess, name string) service.UserDTO {
	t.Helper()
	var u service.UserDTO
	json.Unmarshal(admin.want(t, "POST", "/api/v1/users", map[string]any{"kind": "agent", "name": name}, 201), &u)
	return u
}

func TestAgentAccountREST(t *testing.T) {
	srv, _ := usersServer(t, "infra", "docs")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	_, mia := newUser(t, admin, "mia")

	bot := newAgent(t, admin, "bot-docs")
	if bot.Kind != service.KindAgent || bot.Author != "bot-docs" || bot.Role != service.RoleMember || bot.HasPassword {
		t.Fatalf("агент: %+v", bot)
	}
	// В уже заведённых проектах у нового агента роли нет.
	for _, p := range []string{"infra", "docs"} {
		if got := memberRole(t, admin, p, bot.ID); got != "" {
			t.Errorf("новый агент уже участник %s: %s", p, got)
		}
	}
	// Проект, заведённый позже агента, сразу даёт ему Developer, как и остальным агентам.
	admin.want(t, "POST", "/api/v1/projects", map[string]any{"key": "later", "name": "Later"}, 201)
	if got := memberRole(t, admin, "later", bot.ID); got != "developer" {
		t.Errorf("роль агента в новом проекте: %q, ждали developer", got)
	}
	tok := issueToken(t, admin, bot.ID).Token
	for project, code := range map[string]int{"later": 201, "infra": 404} {
		if got, out := withToken(t, srv, tok, "POST", "/api/v1/issues", map[string]any{"title": "from bot", "project": project}); got != code {
			t.Errorf("запись агента в %s: %d, ждали %d: %s", project, got, code, out)
		}
	}
	for _, name := range []string{"bot-docs", "mia", "owner"} {
		admin.want(t, "POST", "/api/v1/users", map[string]any{"kind": "agent", "name": name}, 409)
	}
	for _, b := range []map[string]any{
		{"kind": "agent"}, {"kind": "agent", "name": "x1", "password": "secret-password"}, {"kind": "agent", "name": "x2", "role": "admin"},
		{"kind": "agent", "name": "x3", "username": "x3"}, {"kind": "owner", "username": "boss", "password": "secret-password"},
	} {
		admin.want(t, "POST", "/api/v1/users", b, 400)
	}
	mia.want(t, "POST", "/api/v1/users", map[string]any{"kind": "agent", "name": "bot-mia"}, 403)
	if code, _ := asAgent(t, srv, "POST", "/api/v1/users", map[string]any{"kind": "agent", "name": "bot-tok"}); code != 403 {
		t.Errorf("агент по токену: %d", code)
	}
	if out := string(admin.want(t, "GET", "/api/v1/audit", nil, 200)); !strings.Contains(out, "bot-docs") {
		t.Error("создания агента нет в журнале")
	}
}

// Токен виден один раз: ни страницы, ни ответы, ни журнал его больше не показывают.
func TestTokenShownOnce(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	bot := newAgent(t, admin, "bot-docs")
	setRole(t, admin, "infra", bot.ID, "developer")
	tok := issueToken(t, admin, bot.ID).Token
	if code, out := withToken(t, srv, tok, "POST", "/api/tasks", map[string]any{"title": "from bot", "project": "infra"}); code != 201 {
		t.Fatalf("запись по токену: %d %s", code, out)
	}
	secret := tok[strings.LastIndex(tok, "_")+1:]
	for _, path := range []string{"/settings/users", "/settings/permissions", "/settings/projects/infra", "/settings/workspace", "/account",
		"/api/v1/users", fmt.Sprintf("/api/v1/users/%d/tokens", bot.ID), "/api/v1/audit", "/api/v1/projects/infra/access"} {
		if out := string(admin.want(t, "GET", path, nil, 200)); strings.Contains(out, secret) {
			t.Errorf("%s: токен виден", path)
		}
	}
	// Последняя активность агента и вошедшего владельца — на странице.
	page := string(admin.want(t, "GET", "/settings/users", nil, 200))
	for _, id := range []int64{bot.ID, 1} {
		row := regexp.MustCompile(fmt.Sprintf(`(?s)<tr data-user="%d".*?</tr>`, id)).FindString(page)
		if !strings.Contains(row, "<time datetime=") {
			t.Errorf("пользователь %d: нет последней активности: %s", id, row)
		}
	}
}

// Учётку владельца меняет только он сам, и только пароль: роль и блокировка неизменны.
func TestOwnerAccountIsGuarded(t *testing.T) {
	srv, _ := usersServer(t)
	owner := mustLogin(t, srv, "owner", "owner-password-1")
	mia, ms := newUser(t, owner, "mia")
	owner.want(t, "PATCH", fmt.Sprintf("/api/v1/users/%d", mia.ID), map[string]any{"role": "admin"}, 200)

	for _, who := range []*sess{ms, owner} {
		who.want(t, "PATCH", "/api/v1/users/1", map[string]any{"role": "member"}, 409)
		who.want(t, "PATCH", "/api/v1/users/1", map[string]any{"disabled": true}, 409)
	}
	ms.want(t, "POST", "/api/v1/users/1/password", map[string]any{"password": "taken-over-pass-1"}, 403)
	if s, _ := loginAs(t, srv, "owner", "taken-over-pass-1"); s != nil {
		t.Fatal("чужой администратор сменил пароль владельца")
	}
	owner.want(t, "GET", "/settings/users", nil, 200) // вход владельца жив

	reset := regexp.MustCompile(`(?s)<tr data-user="1".*?</tr>`)
	if row := reset.FindString(string(ms.want(t, "GET", "/settings/users", nil, 200))); row == "" || strings.Contains(row, "data-act=") {
		t.Errorf("администратору видны действия над владельцем: %s", row)
	}
	if row := reset.FindString(string(owner.want(t, "GET", "/settings/users", nil, 200))); !strings.Contains(row, `data-act="reset"`) {
		t.Error("владелец не видит сброс своего пароля")
	}
	owner.want(t, "POST", "/api/v1/users/1/password", map[string]any{"password": "owner-password-2"}, 200)
	mustLogin(t, srv, "owner", "owner-password-2")
}

// Агент становится глобальным администратором только рукой владельца; пароля у него не бывает.
func TestAgentAccountIsGuarded(t *testing.T) {
	srv, _ := usersServer(t)
	owner := mustLogin(t, srv, "owner", "owner-password-1")
	mia, ms := newUser(t, owner, "mia")
	owner.want(t, "PATCH", fmt.Sprintf("/api/v1/users/%d", mia.ID), map[string]any{"role": "admin"}, 200)
	bot := newAgent(t, owner, "bot-docs")
	path := fmt.Sprintf("/api/v1/users/%d", bot.ID)

	ms.want(t, "PATCH", path, map[string]any{"role": "admin"}, 403)
	ms.want(t, "PATCH", path, map[string]any{"role": "admin", "disabled": true}, 403)
	for _, who := range []*sess{ms, owner} {
		who.want(t, "POST", path+"/password", map[string]any{"password": "agent-password-1"}, 400)
	}
	ms.want(t, "PATCH", path, map[string]any{"disabled": true}, 200)
	ms.want(t, "PATCH", path, map[string]any{"disabled": false}, 200)
	owner.want(t, "PATCH", path, map[string]any{"role": "admin"}, 200)
	// Вернуть права отключённому агенту-администратору — то же назначение; снять их может любой администратор.
	ms.want(t, "PATCH", path, map[string]any{"disabled": true}, 200)
	ms.want(t, "PATCH", path, map[string]any{"disabled": false}, 403)
	ms.want(t, "PATCH", path, map[string]any{"role": "member", "disabled": false}, 200)
}

// Владелец отключён (такая строка могла остаться от прежних версий), последний действующий администратор — mia:
// понизить или отключить её нельзя, пока не появится второй; администратор-агент за второго не считается.
func TestLastAdministratorStays(t *testing.T) {
	srv, st := usersServer(t)
	owner := mustLogin(t, srv, "owner", "owner-password-1")
	mia, ms := newUser(t, owner, "mia")
	bot := newAgent(t, owner, "bot-docs")
	miaPath := fmt.Sprintf("/api/v1/users/%d", mia.ID)
	owner.want(t, "PATCH", miaPath, map[string]any{"role": "admin"}, 200)
	owner.want(t, "PATCH", fmt.Sprintf("/api/v1/users/%d", bot.ID), map[string]any{"role": "admin"}, 200)
	if _, err := st.DB.Exec(`UPDATE users SET disabled_at = '2026-01-01T00:00:00Z' WHERE kind = 'owner'`); err != nil {
		t.Fatal(err)
	}
	for _, body := range []map[string]any{{"role": "member"}, {"disabled": true}} {
		if out := string(ms.want(t, "PATCH", miaPath, body, 409)); !strings.Contains(out, "err.conflict.last_admin") {
			t.Errorf("%v: отказ не про последнего администратора: %s", body, out)
		}
	}
	ms.want(t, "GET", "/settings/users", nil, 200)
	ms.want(t, "POST", "/api/v1/users", map[string]any{"username": "vera", "password": "vera-password-1", "role": "admin"}, 201)
	ms.want(t, "PATCH", miaPath, map[string]any{"role": "member"}, 200)
	ms.want(t, "GET", "/settings/users", nil, 403)
}

// Администратор проекта: свой проект настраивает, чужой, схемы, роли и пользователи закрыты.
func TestProjectAdministratorPages(t *testing.T) {
	srv, _ := usersServer(t, "infra", "docs", "secret")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	lena, ls := newUser(t, admin, "lena")
	mia, _ := newUser(t, admin, "mia")
	setRole(t, admin, "infra", lena.ID, "administrator")
	setRole(t, admin, "docs", lena.ID, "developer")

	page := string(ls.want(t, "GET", "/settings/projects/infra", nil, 200))
	for _, want := range []string{`data-people="infra"`, "data-member-add", `value="user:` + fmt.Sprint(mia.ID) + `"`, "data-scheme-name", `data-act="archive"`} {
		if !strings.Contains(page, want) {
			t.Errorf("нет %q", want)
		}
	}
	for _, bad := range []string{"data-project-scheme", `data-act="delete-project"`, "data-wf-new", `data-new="project"`, `href="/settings/users"`,
		`href="/settings/permissions"`, `href="/settings/workspace`, "secret"} {
		if strings.Contains(page, bad) {
			t.Errorf("администратору проекта видно %q", bad)
		}
	}
	if out := string(ls.want(t, "GET", "/", nil, 200)); !strings.Contains(out, `href="/settings"`) {
		t.Error("нет входа в настройки")
	}
	for path, code := range map[string]int{"/settings/projects/docs": 403, "/settings/projects/secret": 404, "/settings/workspace": 403,
		"/settings/users": 403, "/settings/permissions": 403} {
		ls.want(t, "GET", path, nil, code)
	}

	member := func(project, role string, code int) {
		ls.want(t, "PUT", "/api/v1/projects/"+project+"/access/members",
			map[string]any{"subject_kind": "user", "subject": fmt.Sprint(mia.ID), "role": role}, code)
	}
	member("infra", "viewer", 200)
	member("infra", "", 200)
	member("nowhere", "viewer", 403)
	member("docs", "viewer", 403)
	member("secret", "viewer", 403) // тот же ответ, что и у несуществующего
	ls.want(t, "PUT", "/api/v1/projects/infra/access/scheme", map[string]any{"scheme": 0}, 403)
	ls.want(t, "POST", "/api/v1/permission-schemes", map[string]any{"name": "Own", "grants": map[string][]string{}}, 403)
	ls.want(t, "POST", "/api/v1/groups", map[string]any{"key": "own", "name": "Own"}, 403)
	ls.want(t, "PATCH", fmt.Sprintf("/api/v1/users/%d", lena.ID), map[string]any{"role": "admin"}, 403)
	ls.want(t, "POST", fmt.Sprintf("/api/v1/users/%d/tokens", mia.ID), map[string]any{"name": "x"}, 403)

	// Снял роль с себя — страница закрылась.
	setRole(t, ls, "infra", lena.ID, "")
	ls.want(t, "GET", "/settings/projects/infra", nil, 404)
}

// Viewer: страницы без кнопок правки, прямые запросы отклонены; чужой Origin не проходит и у администратора.
func TestViewerIsReadOnly(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	id := writtenID(t, admin.want(t, "POST", "/api/tasks", map[string]any{"title": "Seeded", "project": "infra"}, 201))
	admin.want(t, "POST", fmt.Sprintf("/api/tasks/%d/comments", id), map[string]any{"text": "note"}, 201)
	sprint := writtenID(t, admin.want(t, "POST", "/api/v1/sprints", map[string]any{"name": "Sprint 1"}, 201))
	vera, vs := newUser(t, admin, "vera")
	setRole(t, admin, "infra", vera.ID, "viewer")

	controls := []string{`draggable="true"`, `class="pick`, `data-new="issue"`, `data-new="sprint"`, `data-new="release"`, "data-status-of", "data-sprint-pick",
		"data-sprint-quick", "data-sprint-edit", "data-sprint-start", "data-form=", "data-inline", "data-comment-delete", `data-reply="`, "data-attach=",
		"data-watch", "data-history-purge", `role="button"`, "data-plan-add", "data-version-edit", `href="/settings"`, "data-bulk-apply", "data-move="}
	for _, path := range []string{"/", "/backlog", "/search?jql=project%3Dinfra", "/sprints", "/sprints/plan", "/releases?project=infra", "/browse/INF-1"} {
		page := string(vs.want(t, "GET", path, nil, 200))
		for _, c := range controls {
			if strings.Contains(page, c) {
				t.Errorf("%s: у viewer есть %s", path, c)
			}
		}
	}
	vs.want(t, "GET", "/settings", nil, 403)
	vs.want(t, "GET", "/settings/projects/infra", nil, 403)
	for _, r := range []struct {
		method, path string
		body         map[string]any
	}{
		{"POST", "/api/tasks", map[string]any{"title": "x", "project": "infra"}},
		{"PATCH", fmt.Sprintf("/api/tasks/%d", id), map[string]any{"title": "x"}},
		{"PATCH", fmt.Sprintf("/api/tasks/%d", id), map[string]any{"status": "in_progress"}},
		{"POST", fmt.Sprintf("/api/tasks/%d/comments", id), map[string]any{"text": "x"}},
		{"POST", "/api/v1/sprints", map[string]any{"name": "x"}},
		{"DELETE", fmt.Sprintf("/api/v1/sprints/%d", sprint), nil},
		{"PATCH", "/api/v1/projects/infra", map[string]any{"name": "x"}},
		{"PUT", "/api/v1/projects/infra/access/members", map[string]any{"subject_kind": "user", "subject": fmt.Sprint(vera.ID), "role": "administrator"}},
	} {
		vs.want(t, r.method, r.path, r.body, 403)
	}

	req, _ := http.NewRequest("POST", srv.URL+"/api/v1/users", strings.NewReader(`{"kind":"agent","name":"bot-csrf"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.AddCookie(admin.cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Errorf("чужой Origin: %d", resp.StatusCode)
	}
}

// Имена из данных экранируются.
func TestAccessPagesEscapeNames(t *testing.T) {
	srv, _ := usersServer(t, "infra")
	admin := mustLogin(t, srv, "owner", "owner-password-1")
	const evil = `<img src=x onerror=alert(1)>`
	bot := newAgent(t, admin, evil)
	admin.want(t, "POST", "/api/v1/roles", map[string]any{"key": "lead", "name": evil}, 201)
	admin.want(t, "POST", "/api/v1/groups", map[string]any{"key": "ops", "name": evil, "members": []int64{bot.ID}}, 201)
	admin.want(t, "PUT", "/api/v1/projects/infra/access/members", map[string]any{"subject_kind": "group", "subject": "ops", "role": "lead"}, 200)
	for _, path := range []string{"/settings/users", "/settings/permissions", "/settings/projects/infra"} {
		page := string(admin.want(t, "GET", path, nil, 200))
		if strings.Contains(page, "<img src=x") || !strings.Contains(page, "&lt;img src=x") {
			t.Errorf("%s: имя не экранировано", path)
		}
	}
}

func memberRole(t *testing.T, admin *sess, project string, user int64) string {
	t.Helper()
	var acc service.ProjectAccessDTO
	json.Unmarshal(admin.want(t, "GET", "/api/v1/projects/"+project+"/access", nil, 200), &acc)
	for _, m := range acc.Members {
		if m.SubjectKind == "user" && m.Subject == fmt.Sprint(user) {
			return m.Role
		}
	}
	return ""
}
