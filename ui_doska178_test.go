//go:build ui

package main

import "testing"

// renameSprint — переименование через общий карандаш: форма «Изменить» своего спринта.
func (u *U) renameSprint(sid int64, name string) {
	u.click(`button[data-sprint-edit-open="` + id(sid) + `"]`)
	u.fill(`form[data-sprint-edit="`+id(sid)+`"] input[name="name"]`, name)
	u.click(`form[data-sprint-edit="` + id(sid) + `"] button:not(.danger)`)
	u.waitToast("Sprint saved", false)
}

// Один карандаш у имени спринта: раскрывает «Изменить» своего спринта, фокус в имени.
func TestBrowserSprintPencilOpensEditDOSKA178(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		act := u.sprint("alpha", "Идущий", nil)
		u.startSprint(act.ID)
		plan := u.sprint("alpha", "План", nil)
		u.login()
		u.open("/sprints?project=alpha")
		if n := u.count("article.sprint button[data-sprint-edit-open]"); n != 2 {
			u.Errorf("карандашей %d, ждали по одному у двух спринтов", n)
		}
		for _, sp := range []*Sprint{act, plan} {
			art := `article[data-sprint="` + id(sp.ID) + `"]`
			u.click(art + ` button[data-sprint-edit-open="` + id(sp.ID) + `"]`)
			u.wait(sp.Name+": форма раскрыта", `document.querySelector('`+art+` details.rel-edit').open`)
			u.wait(sp.Name+": фокус в имени", `document.activeElement === document.querySelector('`+art+` details.rel-edit input[name="name"]')`)
		}
		u.renameSprint(plan.ID, "План-2")
		if s := u.getSprint(plan.ID); s.Name != "План-2" {
			u.Errorf("имя после сохранения: %q", s.Name)
		}
	})
}
