//go:build ui

package web

import "testing"

// Страница пользователей: роль в пуле, срок имени, объединение и удаление агентов с предпросмотром.
func TestBrowserAgentPool(t *testing.T) {
	uiTest(t, func(u *U) {
		u.login()
		u.open("/settings/users")
		add := func(name, role string) {
			u.clickUntil(`[data-new=agent]`, "диалог агента", `document.querySelector("#dlg-agent").open`)
			u.fill(`#dlg-agent input[name=name]`, name)
			u.fill(`#dlg-agent input[name=agent_role]`, role)
			u.click(`#dlg-agent button.primary`)
			u.wait("агент "+name, `!!document.querySelector('tr[data-login="`+name+`"]')`)
		}
		add("bot-main", "dev")
		add("bot-extra", "")
		add("bot-gone", "")
		if got := u.jsStr(`document.querySelector('tr[data-login="bot-main"] [data-pool-role]').value`); got != "dev" {
			t.Errorf("роль в пуле: %q", got)
		}
		u.setValue(`[data-lease] input[name=lease_minutes]`, "15")
		u.click(`[data-lease] button`)
		u.waitToast("Saved", false)

		u.click(`tr[data-login="bot-extra"] [data-pick]`)
		u.clickUntil(`[data-cleanup=merge]`, "предпросмотр", `document.querySelector("#dlg-cleanup").open`)
		u.setValue(`#dlg-cleanup select[name=into]`, u.jsStr(`[...document.querySelector("#dlg-cleanup select[name=into]").options].find((o) => o.text === "bot-main").value`))
		u.wait("что изменится", `document.querySelector("#dlg-cleanup [data-preview]").textContent.includes("alias of bot-main")`)
		u.click(`#dlg-cleanup [data-apply]`)
		u.wait("свёрнут", `!!document.querySelector('[data-retired] tr[data-login="bot-extra"]')`)

		u.click(`tr[data-login="bot-gone"] [data-pick]`)
		u.clickUntil(`[data-cleanup=delete]`, "предпросмотр", `document.querySelector("#dlg-cleanup").open`)
		u.wait("можно применить", `!document.querySelector("#dlg-cleanup [data-apply]").disabled`)
		u.click(`#dlg-cleanup [data-apply]`)
		u.wait("удалён", `!document.querySelector('tr[data-login="bot-gone"]')`)
	})
}
