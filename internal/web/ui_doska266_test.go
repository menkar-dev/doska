//go:build ui

package web

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Администратором агента делает владелец, подтвердив, что это значит; другой администратор может только снять права.
func TestBrowserAgentAdminDOSKA266(t *testing.T) {
	uiTest(t, func(u *U) {
		const row = `tr[data-login="bot-docs"]`
		sel := row + ` [data-role]`
		ask := `document.querySelector("[data-ask]").open`
		role := func() string {
			return u.jsStr(`fetch("/api/v1/users").then((r) => r.json()).then((d) => d.items.find((x) => x.author === "bot-docs").role)`)
		}
		u.login()
		for _, body := range []string{`{"kind":"agent","name":"bot-docs"}`, `{"username":"lena","password":"lena-password-1","role":"admin"}`} {
			if got := u.send("POST", "/api/v1/users", body); got != "201" {
				t.Fatalf("учётка: %s", got)
			}
		}
		u.open("/settings/users")
		pick := func(v string) { u.js(`(() => { const s = document.querySelector('`+sel+`'); s.focus(); s.value = "`+v+`"; s.dispatchEvent(new Event("change", { bubbles: true })); })()`, nil) }

		u.manualDialogs()
		pick("admin")
		u.wait("подтверждение", ask)
		time.Sleep(refreshWait()) // строка успевает обновиться под открытым диалогом
		txt := u.text("[data-ask-text]")
		for _, want := range []string{"bot-docs", "every project", "settings", "Users, roles and tokens stay out"} {
			if !strings.Contains(txt, want) {
				t.Errorf("в подтверждении нет %q: %s", want, txt)
			}
		}
		if dir := shotDir(); dir != "" {
			u.dark(true)
			u.shot(filepath.Join(dir, "266-confirm-en-dark-375.png"), 375)
			u.dark(false)
			u.viewport(1280, 900)
		}
		u.key("Escape")
		u.wait("отмена", `!`+ask+` && document.querySelector('`+sel+`').value === "member"`)
		if got := role(); got != "member" {
			t.Fatalf("после отмены: %s", got)
		}
		if !u.jsBool(`document.activeElement === document.querySelector('` + sel + `')`) {
			t.Error("после отмены фокус не вернулся в выбор роли")
		}

		grant := func() {
			pick("admin")
			u.wait("подтверждение", ask)
			u.key("Enter")
			u.waitToast("Saved", false)
			if got := role(); got != "admin" {
				t.Fatalf("после подтверждения: %s", got)
			}
		}
		grant()
		// Снимает владелец без вопросов: вернуть он может сам.
		pick("member")
		u.wait("снято", `fetch("/api/v1/users").then((r) => r.json()).then((d) => d.items.find((x) => x.author === "bot-docs").role === "member")`)
		u.open("/settings/users")
		grant()
		u.open("/settings/users")
		if dir := shotDir(); dir != "" {
			u.shot(filepath.Join(dir, "266-owner-en-light-1280.png"), 1280)
			u.lang("ru")
			u.open("/settings/users")
			pick("admin")
			u.wait("подтверждение", ask)
			u.shot(filepath.Join(dir, "266-confirm-ru-light-375.png"), 375)
			u.viewport(1280, 900)
			u.key("Escape")
			u.lang("en")
			u.open("/settings/users")
		}
		u.logout()

		u.loginUser("lena", "lena-password-1")
		u.open("/settings/users")
		if n := u.count(sel); n != 0 {
			t.Error("другому администратору показан выбор роли агента")
		}
		if dir := shotDir(); dir != "" {
			u.shot(filepath.Join(dir, "266-admin-en-light-1280.png"), 1280)
		}
		u.click(row + ` [data-act=demote]`)
		u.wait("подтверждение", ask)
		u.click(`[data-ask-ok]`)
		u.waitToast("Saved", false)
		u.wait("кнопки больше нет", `!!document.querySelector('`+row+`') && !document.querySelector('`+row+` [data-act=demote]')`)
		if got := role(); got != "member" {
			t.Errorf("после снятия: %s", got)
		}
	})
}
