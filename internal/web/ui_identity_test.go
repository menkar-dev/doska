//go:build ui

package web

import "testing"

// Привязка внешнего входа из строки пользователя: пробелы по краям обрезаются, отвязка — через подтверждение
// (на него отвечает стенд).
func TestBrowserIdentityLink(t *testing.T) {
	uiTest(t, func(u *U) {
		u.person("erin")
		u.login()
		u.open("/settings/users")
		row := `tr[data-login="erin"] [data-act=identities]`
		open := func() {
			u.clickUntil(row, "диалог входов", `document.querySelector("#dlg-identities").open`)
		}
		open()
		u.fill(`#dlg-identities input[name=provider]`, "ldap")
		u.fill(`#dlg-identities input[name=subject]`, "  uid=erin  ")
		u.click(`#dlg-identities button.primary`)
		u.waitToast("Sign-in linked to erin", false)
		open()
		u.wait("привязка в списке", `!!document.querySelector('#dlg-identities button[data-subject="uid=erin"]')`)
		if u.jsBool(`!!document.querySelector('#dlg-identities button[data-provider=builtin]')`) {
			t.Error("встроенный вход предлагают отвязать")
		}
		u.click(`#dlg-identities button[data-provider=ldap]`)
		u.wait("отвязано", `!document.querySelector('#dlg-identities button[data-provider=ldap]')`)
	})
}
