//go:build ui

package web

import (
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

func (u *U) renameSprint(sid int64, name string) {
	if !u.jsBool(`document.querySelector('article[data-sprint="` + id(sid) + `"] details.rel-edit').open`) {
		u.click(`button[data-sprint-edit-open="` + id(sid) + `"]`)
	}
	u.fill(`form[data-sprint-edit="`+id(sid)+`"] input[name="name"]`, name)
	u.click(`form[data-sprint-edit="` + id(sid) + `"] button:not(.danger)`)
	u.waitToast("Sprint saved", false)
}

func TestBrowserSprintPencilOpensEdit(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		act := u.sprint("alpha", "Идущий", nil)
		u.startSprint(act.ID)
		plan := u.sprint("alpha", "План", map[string]any{"start_date": "2027-01-04", "end_date": "2027-01-18"})
		u.login()
		u.open("/sprints?project=alpha")
		if n := u.count("article.sprint button[data-sprint-edit-open]"); n != 2 {
			u.Errorf("карандашей %d, ждали по одному у двух спринтов", n)
		}
		if n := u.count(`article[data-sprint="` + id(plan.ID) + `"] input[name=end_date]`); n != 1 {
			u.Errorf("полей «конец» у запланированного спринта: %d, ждали одно", n)
		}
		for _, sp := range []*store.Sprint{act, plan} {
			art := `article[data-sprint="` + id(sp.ID) + `"]`
			u.click(art + ` button[data-sprint-edit-open="` + id(sp.ID) + `"]`)
			u.wait(sp.Name+": форма раскрыта", `document.querySelector('`+art+` details.rel-edit').open`)
			u.wait(sp.Name+": фокус в имени", `document.activeElement === document.querySelector('`+art+` details.rel-edit input[name="name"]')`)
		}
		if !u.jsBool(`!!document.querySelector('article[data-sprint="` + id(plan.ID) + `"] header > form[data-sprint-start] input[name="goal"]')`) {
			u.Errorf("цель и «Начать спринт» не в шапке запланированного спринта")
		}
		planBtn := `button[data-sprint-edit-open="` + id(plan.ID) + `"]`
		if u.jsStr(`document.querySelector('`+planBtn+`').getAttribute("aria-expanded")`) != "true" {
			u.Errorf("aria-expanded у открытой формы не true")
		}
		if !u.jsBool(`(() => { const h = document.querySelector('article[data-sprint="` + id(plan.ID) + `"] header'); return !!h.querySelector("details.rel-edit[open] form[data-sprint-edit]") })()`) {
			u.Errorf("форма правки не под заголовком спринта")
		}
		art := `article[data-sprint="` + id(plan.ID) + `"]`
		if u.jsBool(`getComputedStyle(document.querySelector('` + art + ` header > form[data-sprint-start]')).display !== "none"`) {
			u.Errorf("в режиме правки форма старта не скрыта")
		}
		if u.jsBool(`getComputedStyle(document.querySelector('` + art + ` header > h2')).display !== "none"`) {
			u.Errorf("в режиме правки заголовок-просмотр не скрыт")
		}
		u.click(art + ` button[data-sprint-edit-cancel]`)
		u.wait("«Отмена» возвращает просмотр", `!document.querySelector('`+art+` details.rel-edit').open`)
		u.wait("фокус на карандаше", `document.activeElement === document.querySelector('`+planBtn+`')`)
		u.click(planBtn)
		u.key("Escape")
		u.wait("Esc возвращает просмотр", `!document.querySelector('`+art+` details.rel-edit').open`)
		u.renameSprint(plan.ID, "План-2")
		if s := u.getSprint(plan.ID); s.Name != "План-2" {
			u.Errorf("имя после сохранения: %q", s.Name)
		}
		u.wait("после сохранения — просмотр с новым именем", `!document.querySelector('`+art+` details.rel-edit').open && document.querySelector('`+art+` header > h2').textContent.includes("План-2")`)
		if !u.jsBool(`document.querySelector('article[data-sprint="` + id(act.ID) + `"] details.rel-edit').open`) {
			u.Errorf("раскрытая «Изменить» другого спринта закрылась после сохранения")
		}
	})
}
