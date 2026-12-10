//go:build ui

package main

import "testing"

// Ярлык с датами спринта — кнопка: раскрывает «Изменить» своего спринта, фокус в поле даты.
func TestBrowserSprintDatesChipOpensEditDOSKA178(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		act := u.sprint("alpha", "Идущий", nil)
		u.startSprint(act.ID)
		plan := u.sprint("alpha", "План", nil)
		u.login()
		u.open("/sprints?project=alpha")
		for _, sp := range []*Sprint{act, plan} {
			art := `article[data-sprint="` + id(sp.ID) + `"]`
			u.click(art + ` button[data-sprint-edit-open="` + id(sp.ID) + `"]`)
			u.wait(sp.Name+": форма раскрыта", `document.querySelector('`+art+` details.rel-edit').open`)
			u.wait(sp.Name+": фокус в дате", `document.activeElement === document.querySelector('`+art+` details.rel-edit input[type="date"]')`)
		}
		if u.jsBool(`document.querySelectorAll("details.rel-edit[open]").length !== 2`) {
			u.Errorf("раскрыто не ровно две формы")
		}
	})
}
