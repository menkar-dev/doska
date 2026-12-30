//go:build ui

package web

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

func (u *U) asToken(tok, method, path, body string) int {
	req, _ := http.NewRequestWithContext(u.ctx, method, u.base+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		u.Fatalf("%s %s: %v", method, path, err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func (u *U) send(method, path, body string) string {
	b := "undefined"
	if body != "" {
		b = jsq(body)
	}
	return u.jsStr(fmt.Sprintf(`fetch(%s, {method: %s, headers: {"Content-Type": "application/json"}, body: %s}).then((r) => String(r.status))`, jsq(path), jsq(method), b))
}

func (u *U) person(name string) *store.User {
	p, err := u.st.CreateUser(context.Background(), store.UserInput{Username: name, Password: name + "-password-1"})
	if err != nil {
		u.Fatalf("пользователь %s: %v", name, err)
	}
	return p
}

func (u *U) role(project string, user int64, role string) {
	if got := u.send("PUT", "/api/v1/projects/"+project+"/access/members", fmt.Sprintf(`{"subject_kind":"user","subject":"%d","role":"%s"}`, user, role)); got != "200" {
		u.Fatalf("роль %s: %s", role, got)
	}
}

// menu presses an item of a <details> menu: "me", "more", "yt-filters", "yt-view"
func (u *U) menu(name, sel string) {
	u.wait("the menu "+name, `!!document.querySelector("details.`+name+`")`)
	if !u.jsBool(`document.querySelector("details.` + name + `").open`) {
		u.click("details." + name + " > summary")
	}
	u.click(sel)
}

// the JQL field and the saved-filter button of the board are inside "Filters"
func (u *U) openFilters() {
	u.wait("the board's filters", `!!document.querySelector("details.yt-filters")`)
	if !u.jsBool(`document.querySelector("details.yt-filters").open`) {
		u.click("details.yt-filters > summary")
	}
}

func (u *U) logout() { u.nav(func() { u.menu("me", `form.logout button`) }) }

func TestBrowserAgentOnboarding(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		u.login()
		u.open("/settings/users")
		u.clickUntil(`[data-new=agent]`, "диалог агента", `document.querySelector("#dlg-agent").open`)
		u.fill(`#dlg-agent input[name=name]`, "bot-docs")
		if !u.jsBool(`document.querySelector("#dlg-agent [name=role]").disabled`) {
			t.Error("роль доступна без проекта")
		}
		u.click(`#dlg-agent button.primary`)
		u.waitToast("It sees none of the existing projects", false)
		row := `tr[data-login="bot-docs"]`
		u.wait("строка агента", `!!document.querySelector('`+row+`')`)
		u.clickUntil(row+` [data-act=tokens]`, "диалог токенов", `document.querySelector("#dlg-tokens").open`)
		u.clickUntil(`#dlg-tokens [data-token-new]`, "новый токен", `document.querySelector("#dlg-token-new").open`)
		u.fill(`#dlg-token-new input[name=name]`, "docs pipeline")
		u.click(`#dlg-token-new button.primary`)
		u.wait("токен показан", `document.querySelector("#dlg-token-once").open && document.querySelector("[data-token-once]").textContent !== ""`)
		tok := u.text("[data-token-once]")
		if !strings.HasPrefix(tok, "dsk_") {
			t.Fatalf("в диалоге не токен (длина %d)", len(tok))
		}
		u.click(`#dlg-token-once [data-token-copy]`)
		u.wait("ответ копирования", `document.querySelector("#toast").className.includes("show")`)
		u.click(`#dlg-token-once button.primary`)
		u.wait("диалог закрыт", `!document.querySelector("#dlg-token-once").open`)
		u.wait("токен в списке", `document.querySelectorAll("#dlg-tokens tr[data-token]").length === 1`)
		if u.jsBool(`document.documentElement.outerHTML.includes(` + jsq(tok) + `)`) {
			t.Error("токен остался на странице")
		}
		task := `{"title":"from bot","project":"alpha"}`
		if c := u.asToken(tok, "POST", "/api/v1/issues", task); c != 404 {
			t.Errorf("без роли: %d, ждали 404", c)
		}

		u.open("/settings/projects/alpha#people")
		opt := u.jsStr(`[...document.querySelectorAll("[data-member-add] [name=subject] option")].find((o) => o.textContent.includes("bot-docs")).value`)
		u.setValue(`[data-member-add] [name=subject]`, opt)
		u.setValue(`[data-member-add] [name=role]`, "developer")
		u.click(`[data-member-add] button`)
		u.confirmRights()
		u.waitToast("Members saved", false) // иначе его примет ожидание смены роли
		u.wait("участник", `!!document.querySelector('#people tr[data-label="bot-docs"]')`)
		if c := u.asToken(tok, "POST", "/api/v1/issues", task); c != 201 {
			t.Errorf("с ролью Developer: %d, ждали 201", c)
		}
		u.setValue(`#people tr[data-label="bot-docs"] [data-member-role]`, "viewer")
		u.confirmRights()
		u.waitToast("Members saved", false)
		if c := u.asToken(tok, "POST", "/api/v1/issues", task); c != 403 {
			t.Errorf("с ролью Viewer: %d, ждали 403", c)
		}
		u.click(`#people tr[data-label="bot-docs"] [data-member-remove]`)
		u.confirmRights()
		u.wait("снят", `!document.querySelector('#people tr[data-label="bot-docs"]')`)

		u.open("/settings/users")
		u.clickUntil(`[data-new=agent]`, "диалог агента", `document.querySelector("#dlg-agent").open`)
		u.fill(`#dlg-agent input[name=name]`, "bot-ready")
		u.setValue(`#dlg-agent [name=project]`, "alpha")
		u.setValue(`#dlg-agent [name=role]`, "developer")
		u.click(`#dlg-agent button.primary`)
		u.waitToast("Agent bot-ready created", false)
		u.open("/settings/projects/alpha#people")
		if got := u.jsStr(`document.querySelector('#people tr[data-label="bot-ready"] [data-member-role]')?.value || ""`); got != "developer" {
			t.Errorf("роль нового агента: %q", got)
		}

		u.open("/settings/users")
		u.clickUntil(row+` [data-act=tokens]`, "диалог токенов", `document.querySelector("#dlg-tokens").open`)
		u.wait("список", `!!document.querySelector("#dlg-tokens [data-token-revoke]")`)
		u.click(`#dlg-tokens [data-token-revoke]`)
		u.wait("отозван", `!document.querySelector("#dlg-tokens [data-token-revoke]")`)
		if c := u.asToken(tok, "GET", "/api/v1/issues", ""); c != 401 {
			t.Errorf("отозванный токен: %d", c)
		}
	})
}

func TestBrowserViewer(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		d := u.task("alpha", "Visible", nil)
		u.task("alpha", "Taken", map[string]any{"status": "in_progress"})
		v := u.person("vera")
		u.st.SetMember(context.Background(), "alpha", v.ID, store.RoleViewer)
		u.loginUser("vera", "vera-password-1")
		visible := `[...document.querySelectorAll('#main [draggable=true], #main input.pick, #main [data-new], #main select[data-status-of], #main [data-sprint-pick], #main [data-sprint-quick], #main [data-form], #main [data-inline], #main [role=button], header .cmd-open, header nav a[href="/settings"]')].filter((e) => e.offsetParent !== null).length`
		for _, path := range []string{"/", "/backlog", "/search?jql=project%3Dalpha", "/sprints", "/sprints/plan", "/releases?project=alpha", "/browse/" + d.Handle()} {
			u.open(path)
			if n := u.jsInt(visible); n != 0 {
				t.Errorf("%s: у viewer видно кнопок правки: %d", path, n)
			}
		}
		u.open("/")
		u.key("?")
		u.wait("справка", `!!document.querySelector("#keys-help")`)
		help := u.text("#keys-help")
		for _, bad := range []string{"Ctrl+Alt+J", "Ctrl+M", "Ctrl+Z"} {
			if strings.Contains(help, bad) {
				t.Errorf("в справке viewer есть %s", bad)
			}
		}
		for _, r := range [][3]string{
			{"POST", "/api/v1/issues", `{"title":"x","project":"alpha"}`},
			{"PATCH", "/api/v1/issues/" + id(d.ID), `{"title":"x"}`},
			{"POST", "/api/v1/issues/" + id(d.ID) + "/comments", `{"text":"x"}`},
			{"PUT", "/api/v1/projects/alpha/access/members", fmt.Sprintf(`{"subject_kind":"user","subject":"%d","role":"administrator"}`, v.ID)},
			{"GET", "/settings/projects/alpha", ""},
		} {
			if got := u.send(r[0], r[1], r[2]); got != "403" {
				t.Errorf("%s %s: %s, ждали 403", r[0], r[1], got)
			}
		}
	})
}

func TestBrowserProjectAdmin(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		u.project("beta", "Beta")
		lena, mia := u.person("lena"), u.person("mia")
		u.login()
		u.role("alpha", lena.ID, "administrator")
		u.role("beta", lena.ID, "developer")
		u.logout()

		u.loginUser("lena", "lena-password-1")
		u.nav(func() { u.menu("me", `header a[href="/settings"]`) })
		if got := u.url(); !strings.HasPrefix(got, "/settings/projects/alpha") {
			t.Fatalf("настройки открылись на %s", got)
		}
		if n := u.count("[data-project-pick] option"); n != 1 {
			t.Errorf("в выборе проектов: %d", n)
		}
		if n := u.count(`[data-project-scheme], [data-act=delete-project], [data-wf-new], [data-new=project], a[href="/settings/users"]`); n != 0 {
			t.Errorf("видны действия глобального администратора: %d", n)
		}
		u.setValue(`[data-member-add] [name=subject]`, fmt.Sprintf("user:%d", mia.ID))
		u.setValue(`[data-member-add] [name=role]`, "viewer")
		u.click(`[data-member-add] button`)
		u.confirmRights()
		u.wait("mia в проекте", `!!document.querySelector('#people tr[data-label="mia"]') && document.querySelector("[data-viewers]").textContent.includes("mia")`)
		body := fmt.Sprintf(`{"subject_kind":"user","subject":"%d","role":"viewer"}`, mia.ID)
		for path, want := range map[string]string{"/api/v1/projects/beta/access/members": "403", "/api/v1/projects/alpha/access/members": "200"} {
			if got := u.send("PUT", path, body); got != want {
				t.Errorf("PUT %s: %s, ждали %s", path, got, want)
			}
		}
		if got := u.send("GET", "/settings/projects/beta", ""); got != "403" {
			t.Errorf("настройки чужого проекта: %s", got)
		}
		u.click(`#people tr[data-label="lena"] [data-member-remove]`)
		u.wait("показ последствий", `document.querySelector("#dlg-rights").open`)
		u.nav(func() { u.click(`#dlg-rights button.primary`) })
		if u.count(`header a[href="/settings"]`) != 0 {
			t.Error("после снятия роли остались настройки")
		}
	})
}

// confirms the preview that stands between a change and its saving
func (u *U) confirmRights() {
	u.wait("показ последствий", `document.querySelector("#dlg-rights").open`)
	u.click(`#dlg-rights button.primary`)
	u.wait("показ закрыт", `!document.querySelector("#dlg-rights").open`)
}

func TestBrowserPermissions(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		mia := u.person("mia")
		u.login()
		u.open("/settings/permissions")
		u.clickUntil(`[data-new=role]`, "диалог роли", `document.querySelector("#dlg-role").open`)
		u.fill(`#dlg-role input[name=name]`, "Tester")
		u.click(`#dlg-role button.primary`)
		u.wait("роль", `!!document.querySelector('tr[data-role-key="tester"]')`)
		u.clickUntil(`[data-new=group]`, "диалог группы", `document.querySelector("#dlg-group").open`)
		u.fill(`#dlg-group input[name=name]`, "Quality")
		u.click(`#dlg-group button.primary`)
		u.wait("группа", `!!document.querySelector('[data-group-key="quality"]')`)
		u.click(`[data-group-key="quality"] summary`)
		u.click(fmt.Sprintf(`[data-group-key="quality"] [data-member][value="%d"]`, mia.ID))
		u.click(`[data-group-key="quality"] button.primary`)
		u.wait("состав", `document.querySelector('[data-group-key="quality"] summary').textContent.includes("1 member")`)

		for _, p := range []string{service.PermBrowse, service.PermComment} {
			u.click(`[data-scheme-id][open] [data-grant="` + p + `"][value="tester"]`)
		}
		u.click(`[data-scheme-id][open] button.primary`)
		u.waitToast("Saved", false)
		u.open("/settings/permissions")
		if got := u.jsStr(`[...document.querySelectorAll('[data-grant][value="tester"]:checked')].map((c) => c.dataset.grant).join(",")`); got != "browse,comment" {
			t.Fatalf("права роли: %s", got)
		}
		if u.count(`tr[data-role-key="viewer"] [data-do="role-delete"]`) != 0 {
			t.Error("встроенную роль предлагают удалить")
		}
		if got := u.send("PUT", "/api/v1/projects/alpha/access/members", `{"subject_kind":"group","subject":"quality","role":"tester"}`); got != "200" {
			t.Fatalf("роль группе: %s", got)
		}
		u.logout()

		u.loginUser("mia", "mia-password-1")
		d := u.task("alpha", "Look", nil)
		u.open("/browse/" + d.Handle())
		if u.count(`form[data-form=comment]`) != 1 || u.count(`#main [data-inline], #main .fr[role=button]`) != 0 {
			t.Error("роль с правом комментировать: форма комментария есть, правки полей нет")
		}
		u.open("/account")
		u.wait("токенов нет", `document.querySelector("[data-tokens-list]").textContent !== ""`)
		u.clickUntil(`[data-token-new]`, "новый токен", `document.querySelector("#dlg-token-new").open`)
		u.fill(`#dlg-token-new input[name=name]`, "laptop")
		u.click(`#dlg-token-new button.primary`)
		u.wait("показан", `document.querySelector("#dlg-token-once").open`)
		u.click(`#dlg-token-once button.primary`)
		u.wait("в списке", `document.querySelectorAll("#main tr[data-token]").length === 1`)
		u.nav(func() { u.click(`#language button`) })
		if got := u.jsStr(`document.documentElement.lang`); got != "ru" {
			t.Errorf("язык: %s", got)
		}
	})
}

// UI_SHOTS=каталог
func TestBrowserAccessShots(t *testing.T) {
	dir := os.Getenv("UI_SHOTS")
	if dir == "" {
		t.Skip("UI_SHOTS не задан")
	}
	os.MkdirAll(dir, 0o755)
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		u.project("beta", "Beta")
		d := u.task("alpha", "Check the export", nil)
		u.task("alpha", "Write release notes", map[string]any{"status": "in_progress"})
		lena, mia, vera := u.person("lena"), u.person("mia"), u.person("vera")
		u.login()
		for _, name := range []string{"bot-docs", "bot-review"} {
			if got := u.send("POST", "/api/v1/users", `{"kind":"agent","name":"`+name+`"}`); got != "201" {
				t.Fatalf("агент: %s", got)
			}
		}
		u.send("POST", "/api/v1/groups", fmt.Sprintf(`{"key":"quality","name":"Quality","members":[%d,%d]}`, mia.ID, vera.ID))
		u.send("POST", "/api/v1/roles", `{"key":"tester","name":"Tester"}`)
		u.send("POST", "/api/v1/users/"+id(lena.ID)+"/tokens", `{"name":"laptop"}`)
		u.role("alpha", lena.ID, "administrator")
		u.role("alpha", vera.ID, "viewer")
		u.send("PUT", "/api/v1/projects/alpha/access/members", `{"subject_kind":"group","subject":"quality","role":"developer"}`)
		both := func(name string) {
			for _, dark := range []bool{false, true} {
				u.dark(dark)
				theme := map[bool]string{false: "light", true: "dark"}[dark]
				u.shot(filepath.Join(dir, name+"-"+theme+".png"), 1440)
			}
			u.dark(false)
		}
		u.open("/settings/users")
		both("users")
		u.shot(filepath.Join(dir, "users-390-light.png"), 390)
		u.viewport(1440, 900)
		u.clickUntil(`[data-new=agent]`, "диалог агента", `document.querySelector("#dlg-agent").open`)
		both("new-agent")
		u.key("Escape")
		u.wait("диалог агента закрыт", `!document.querySelector("#dlg-agent").open`)
		u.clickUntil(`tr[data-login="lena"] [data-act=tokens]`, "токены", `document.querySelector("#dlg-tokens").open`)
		u.wait("список", `!!document.querySelector("#dlg-tokens tr[data-token]")`)
		both("tokens")
		u.open("/settings/permissions")
		both("permissions")
		u.open("/settings/projects/alpha")
		both("project-people")
		u.shot(filepath.Join(dir, "project-people-390-light.png"), 390)
		u.logout()
		u.loginUser("lena", "lena-password-1")
		u.open("/settings/projects/alpha")
		both("project-admin")
		u.open("/account")
		u.wait("список", `!!document.querySelector("#main tr[data-token]")`)
		both("account")
		u.logout()
		if err := u.st.SetMember(context.Background(), "beta", vera.ID, store.RoleViewer); err != nil {
			t.Fatal(err)
		}
		v2 := u.person("nora")
		u.st.SetMember(context.Background(), "alpha", v2.ID, store.RoleViewer)
		u.loginUser("nora", "nora-password-1")
		u.open("/?project=alpha")
		both("viewer-board")
		u.open("/backlog?project=alpha")
		both("viewer-backlog")
		u.open("/browse/" + d.Handle())
		both("viewer-issue")
	})
}
