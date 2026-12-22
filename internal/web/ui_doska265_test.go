//go:build ui

package web

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// Настройки и их диалоги не шире экрана телефона; логин и ключ роли не рвутся посреди слова.
func TestBrowserSettingsPhoneDOSKA265(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		lena := u.person("lena-longname")
		u.login()
		u.send("POST", "/api/v1/users", `{"kind":"agent","name":"bot-documentation"}`)
		u.send("POST", "/api/v1/groups", fmt.Sprintf(`{"key":"quality","name":"Quality","members":[%d]}`, lena.ID))
		u.role("alpha", lena.ID, "administrator")
		dir := shotDir()
		// Чем страница или диалог шире положенного; пусто — всё помещается.
		wide := `(() => {
			const w = window.innerWidth, out = [];
			if (document.documentElement.scrollWidth > screen.width || w > screen.width) out.push("страница " + document.documentElement.scrollWidth);
			for (const d of document.querySelectorAll("dialog[open]")) if (d.scrollWidth > d.clientWidth) out.push(d.id + " " + d.scrollWidth + ">" + d.clientWidth);
			for (const t of document.querySelectorAll(".users-table, .people-table, .roles-table")) {
				const b = t.closest(".body");
				if (b.scrollWidth > b.clientWidth) out.push("карточка " + t.className + " " + b.scrollWidth + ">" + b.clientWidth);
			}
			for (const c of document.querySelectorAll(":is(.users-table, .roles-table) td:first-child code"))
				if (c.getClientRects().length > 1 || c.offsetHeight > 30) out.push("разорван " + c.textContent);
			return out.join("; ");
		})()`
		for _, lang := range []string{"en", "ru"} {
			u.lang(lang)
			for _, p := range []struct{ name, path, dialogs string }{
				{"project", "/settings/projects/alpha", ""},
				{"workspace", "/settings/workspace", "label workflow status"},
				{"users", "/settings/users", "user agent"},
				{"permissions", "/settings/permissions", "role group scheme"},
			} {
				u.open(p.path)
				for _, w := range []int{320, 360, 375, 768} {
					u.viewport(w, 800)
					if got := u.jsStr(wide); got != "" {
						t.Errorf("%s %s %d: %s", lang, p.name, w, got)
					}
					if dir != "" && (w == 375 || w == 320) {
						for _, dark := range []bool{false, true} {
							u.dark(dark)
							u.shot(filepath.Join(dir, fmt.Sprintf("265-%s-%s-%d-%s.png", p.name, lang, w, map[bool]string{false: "light", true: "dark"}[dark])), w)
						}
						u.dark(false)
					}
				}
				for _, kind := range strings.Fields(p.dialogs) {
					u.viewport(768, 800)
					open := `!!document.querySelector("dialog[open]")`
					u.js(`document.querySelector("[data-new=`+kind+`]").click()`, nil)
					u.wait("диалог "+kind, open)
					for _, w := range []int{768, 375, 360, 320} {
						u.viewport(w, 800)
						if got := u.jsStr(wide); got != "" {
							t.Errorf("%s диалог %s %d: %s", lang, kind, w, got)
						}
						if dir != "" && kind == "agent" && w != 768 {
							u.shot(filepath.Join(dir, fmt.Sprintf("265-agent-%s-%d.png", lang, w)), w)
						}
					}
					u.key("Escape")
					u.wait("диалог закрыт", `!`+open)
				}
			}
		}
	})
}
