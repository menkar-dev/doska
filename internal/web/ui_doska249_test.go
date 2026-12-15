//go:build ui

package web

import (
	"fmt"
	"testing"
)

// DOSKA-249: на экране спринтов группировка по эпикам действует на спринт, но не на панель бэклога —
// там задачи идут плоским списком, без заголовков эпиков.
func TestBrowserSprintsGroupingCoversBacklogDOSKA249(t *testing.T) {
	uiTest(t, func(u *U) {
		e1, _, kids := u.epicFixture()
		sp := u.sprint("grp", "Спринт", nil)
		// «в первом А» и «во втором» — в спринте, остальные (включая «вне эпиков») остаются в бэклоге.
		u.patch(kids[0].ID, map[string]any{"sprint": sp.Name})
		u.patch(kids[2].ID, map[string]any{"sprint": sp.Name})
		u.login()
		u.open("/sprints?project=grp&group=epic")

		if n := u.count(`article.sprint section.grp[data-group]`); n != 2 {
			u.Errorf("контроль: групп в спринте %d, ждали 2", n)
		}
		const bl = `.sprint-backlog `
		if n := u.count(bl + `li.srow`); n != 4 {
			u.Fatalf("строк в бэклоге %d, ждали 4 (два эпика, «в первом Б», «вне эпиков»)", n)
		}
		g := bl + `section.grp[data-group="e` + fmt.Sprint(e1.ID) + `"], ` + bl + `section.grp[data-group="s0:e` + fmt.Sprint(e1.ID) + `"]`
		if n := u.count(bl + `section.grp[data-group]`); n != 2 {
			u.Errorf("в панели бэклога групп %d, ждали 2 (эпик и «без эпика»); при group=epic бэклог плоский", n)
		}
		if n := u.count(g); n != 1 {
			u.Errorf("в панели бэклога нет заголовка первого эпика")
		}
	})
}
