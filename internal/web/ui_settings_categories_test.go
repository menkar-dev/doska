//go:build ui

package web

import (
	"strings"
	"testing"
)

func TestBrowserSettingsCategories(t *testing.T) {
	uiTest(t, func(u *U) {
		u.login()
		check := func(lang string, want []string) {
			u.open("/settings/workspace")
			u.wait("редактор процесса", `document.querySelectorAll("[data-statuses] select[data-f=category]").length > 0`)
			got := u.jsStr(`[...document.querySelector("[data-statuses] select[data-f=category]").options].map(o => o.value + "=" + o.text).join("|")`)
			if got != strings.Join(want, "|") {
				u.Errorf("%s: категории %q, ждали %q", lang, got, strings.Join(want, "|"))
			}
		}
		check("en", []string{"backlog=Backlog", "active=In progress", "waiting=Waiting", "done=Done", "cancelled=Cancelled"})
		u.nav(func() { u.click("header.top .hlang button") })
		check("ru", []string{"backlog=Бэклог", "active=В работе", "waiting=Ждёт", "done=Готово", "cancelled=Отменено"})
	})
}
