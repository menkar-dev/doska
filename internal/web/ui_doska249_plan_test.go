//go:build ui

package web

import (
	"fmt"
	"testing"
)

// DOSKA-249: экран планирования группируется по эпикам в обеих панелях, а перетаскивание и
// сворачивание работают внутри групп; без group= разметка прежняя.
func TestBrowserPlanGroupByEpicDOSKA249(t *testing.T) {
	uiTest(t, func(u *U) {
		e1, _, kids := u.epicFixture()
		sp := u.sprint("grp", "Спринт", nil)
		u.patch(kids[0].ID, map[string]any{"sprint": sp.Name})
		u.patch(kids[2].ID, map[string]any{"sprint": sp.Name})
		u.login()

		u.open("/sprints/plan")
		if u.count(`section.grp`) != 0 || u.count(`[data-group-current="none"]`) != 1 {
			u.Errorf("без group= группы не должны появляться, а переключатель должен быть")
		}

		u.open("/sprints/plan?group=epic")
		const bl, sr = `[data-plan-side=backlog] `, `[data-plan-side=sprint] `
		if n := u.count(bl + `section.grp`); n != 2 {
			u.Fatalf("групп в бэклоге %d, ждали 2 (эпик и «без эпика»)", n)
		}
		if n := u.count(sr + `section.grp`); n != 2 {
			u.Fatalf("групп в спринте %d, ждали 2", n)
		}
		if n := u.count(bl+`li.sp-row`) + u.count(sr+`li.sp-row`); n != 6 {
			u.Errorf("строк всего %d, ждали 6", n)
		}
		if u.count(`input[name=group][value=epic]`) != 1 {
			u.Errorf("форма проекта теряет group")
		}

		// Перетаскивание из группы бэклога в спринт: «в первом Б» встаёт в группу первого эпика.
		row := func(id int64) string { return fmt.Sprintf(`li.sp-row[data-id="%d"]`, id) }
		if r := u.planDrag(bl+row(kids[1].ID), sr, 0.5); !r.Accepted {
			u.Fatalf("сброс на спринт не принят")
		}
		u.wait("в спринте две строки первого эпика", fmt.Sprintf(`document.querySelectorAll('%ssection.grp[data-group="s:e%d"] li.sp-row').length === 2`, sr, e1.ID))

		// Ранжирование: строка бэклога из одной группы на строку другой.
		if r := u.planDrag(bl+row(kids[3].ID), bl+row(e1.ID), 0.1); !r.Accepted {
			u.Fatalf("ранжирование в группах не принято")
		}
		u.waitToast("", false)

		// Сворачивание помнится после перезагрузки.
		u.click(bl + `.grp-toggle`)
		u.open("/sprints/plan?group=epic")
		if n := u.count(bl + `section.grp.collapsed`); n != 1 {
			u.Errorf("свёрнутых групп бэклога после перезагрузки %d, ждали 1", n)
		}
	})
}
