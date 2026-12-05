//go:build ui

package main

import (
	"testing"
	"time"
)

// DOSKA-172 (8): общий диалог ввода — фокус в поле, Esc ничего не меняет, Enter отправляет.
func TestBrowserAskDialogDOSKA172(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		sp := u.sprint("alpha", "Старый", nil)
		u.login()
		u.open("/sprints?project=alpha")
		u.manualDialogs()
		btn := `button[data-sprint-rename="` + id(sp.ID) + `"]`

		u.click(btn)
		u.wait("диалог открыт", `document.querySelector("[data-ask]").open`)
		u.wait("фокус в поле", `document.activeElement === document.querySelector("[data-ask] input")`)
		if v := u.jsStr(`document.querySelector("[data-ask] input").value`); v != "Старый" {
			t.Fatalf("поле предзаполнено %q", v)
		}
		u.key("Escape")
		u.wait("диалог закрыт", `!document.querySelector("[data-ask]").open`)
		u.never("запрос после Esc", `document.getElementById("toast").classList.contains("show")`, 600*time.Millisecond)
		if s := u.getSprint(sp.ID); s.Name != "Старый" {
			t.Fatalf("Esc переименовал: %q", s.Name)
		}

		u.click(btn)
		u.wait("диалог открыт", `document.querySelector("[data-ask]").open`)
		u.fill("[data-ask] input", "Новый")
		u.key("Enter")
		u.waitToast("Sprint renamed", false)
		if s := u.getSprint(sp.ID); s.Name != "Новый" {
			t.Fatalf("имя после Enter: %q", s.Name)
		}
	})
}
