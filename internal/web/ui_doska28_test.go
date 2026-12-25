//go:build ui

package web

import "testing"

// нет открытых спринтов — в бэклоге и на странице спринтов не должно
// быть немых строк без кнопок: показывается подсказка, как завести спринт;
// появился спринт — подсказка уходит, у задач есть «→ Sprint» и «Add to sprint…».
func TestBrowserNoSprintHintDOSKA28(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("ns", "NoSprint")
		u.task("ns", "Lonely task", nil)
		u.login()
		u.viewport(1440, 900)
		for _, path := range []string{"/backlog?project=ns", "/sprints?project=ns"} {
			u.open(path)
			if u.count("[data-no-sprint-hint]") != 1 {
				u.Errorf("%s: нет подсказки без спринтов", path)
			}
			if u.count(`.sprint-pick .quick-sprint[data-sprint-id="next"]`) != 1 {
				u.Errorf("%s: без спринтов должен быть «→ Следующий спринт»", path)
			}
		}
		u.sprint("", "Sprint D28", nil)
		for _, path := range []string{"/backlog?project=ns", "/sprints?project=ns"} {
			u.open(path)
			if u.count("[data-no-sprint-hint]") != 0 {
				u.Errorf("%s: подсказка осталась при открытом спринте", path)
			}
			if u.count(".sprint-pick .quick-sprint") != 1 || u.count(".sprint-pick .sprint-open") != 1 {
				u.Errorf("%s: нет «→ Sprint» или «Add to sprint…»", path)
			}
		}
	})
}

// пустой бэклог без открытого спринта — подсказки нет: добавлять нечего.
func TestBrowserNoSprintHintEmptyBacklogDOSKA28(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("em", "Empty")
		u.login()
		u.viewport(1440, 900)
		for _, path := range []string{"/backlog?project=em", "/sprints?project=em"} {
			u.open(path)
			if u.count("[data-no-sprint-hint]") != 0 {
				u.Errorf("%s: подсказка при пустом бэклоге", path)
			}
		}
	})
}
