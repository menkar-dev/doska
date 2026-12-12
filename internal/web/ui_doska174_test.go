//go:build ui

package web

import (
	"context"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// loginUser — вход формой под пользователем (login() входит токеном как владелец).
func (u *U) loginUser(name, pw string) {
	u.open("/login")
	u.fill(`input[name=username]`, name)
	u.fill(`input[name=password]`, pw)
	u.nav(func() { u.click(`main.login form button`) })
	if strings.HasPrefix(u.url(), "/login") {
		u.Fatalf("вход %s не удался: %s", name, u.url())
	}
}

// DOSKA-174: вход логином и паролем, видимость проектов и read-only у viewer в браузере.
func TestBrowserUsersDOSKA174(t *testing.T) {
	uiTest(t, func(u *U) {
		ctx := context.Background()
		u.project("doska", "Doska")
		u.project("tracker", "Tracker")
		d := u.task("doska", "doska visible-d", nil)
		tt := u.task("tracker", "tracker hidden-t", nil)
		a, _ := u.st.CreateUser(ctx, store.UserInput{Username: "alice", Password: "alice-password-1"})
		b, _ := u.st.CreateUser(ctx, store.UserInput{Username: "bob", Password: "bob-password-123"})
		u.st.SetMember(ctx, "doska", a.ID, store.RoleEditor)
		u.st.SetMember(ctx, "tracker", b.ID, store.RoleViewer)

		// Неверный пароль не пускает.
		u.open("/login")
		u.fill(`input[name=username]`, "alice")
		u.fill(`input[name=password]`, "wrong-password")
		u.nav(func() { u.click(`main.login form button`) })
		if !strings.HasPrefix(u.url(), "/login") {
			t.Fatalf("неверный пароль пустил: %s", u.url())
		}

		u.loginUser("alice", "alice-password-1")
		u.open("/backlog")
		body := u.jsStr(`document.body.innerText`)
		if !strings.Contains(body, "visible-d") || strings.Contains(body, "hidden-t") {
			t.Fatalf("бэклог alice: %q", body)
		}
		if u.count(`nav a[href="/settings"]`) != 0 {
			t.Error("alice видит «Settings»")
		}
		if got := u.jsStr(`fetch("/api/tasks/` + id(tt.ID) + `").then(r => String(r.status))`); got != "404" {
			t.Errorf("чужая задача по API: %s", got)
		}
		u.open("/browse/" + d.Handle())
		if u.count(`form[data-form=comment]`) != 1 {
			t.Error("у editor нет формы комментария")
		}
		u.nav(func() { u.click(`form.logout button`) })

		u.loginUser("bob", "bob-password-123")
		u.open("/browse/" + tt.Handle())
		if u.count(`form[data-form=comment]`) != 0 {
			t.Error("у viewer есть форма комментария")
		}
		u.open("/backlog")
		if u.count(`[data-new]`) == 0 || u.jsStr(`getComputedStyle(document.querySelector("[data-new]")).display`) != "none" {
			t.Error("у viewer видны кнопки создания")
		}
		if got := u.jsStr(`fetch("/api/tasks/` + id(d.ID) + `").then(r => String(r.status))`); got != "404" {
			t.Errorf("задача чужого проекта у viewer: %s", got)
		}
	})
}
