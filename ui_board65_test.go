//go:build ui

package main

import (
	"fmt"
	"strings"
	"testing"
)

// DOSKA-65: выбор карточек на доске даёт панель действий.
func TestBrowserBoardSelectionDOSKA65(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Выбор", laneStatuses, nil)
		u.projectWithWorkflow("bl", "Selection", wf)
		sp := u.sprint("", "Sprint P", nil)
		u.startSprint(sp.ID)
		onBoard := u.task("bl", "On the board", map[string]any{"sprint": id(sp.ID), "status": "ready"})
		u.login()
		u.open("/?project=bl")
		u.wait("доска спринта", u.inCol(onBoard.ID, "ready"))

		// Выбор карточки: панель действий, Esc снимает.
		if u.jsBool(`!document.querySelector("[data-board-bar]").hidden`) {
			u.Errorf("панель выбора видна без выбора")
		}
		u.clickJS(fmt.Sprintf(`.card[data-id="%d"] input.csel`, onBoard.ID))
		u.wait("панель выбора", `!document.querySelector("[data-board-bar]").hidden`)
		if !strings.Contains(u.text("[data-board-count]"), "1 selected") {
			u.Errorf("панель выбора: %q", u.text("[data-board-count]"))
		}
		u.key("Escape")
		u.wait("выбор снят", `document.querySelector("[data-board-bar]").hidden`)
		u.clickJS(fmt.Sprintf(`.card[data-id="%d"] input.csel`, onBoard.ID))
		u.clickJS(`[data-board-assign]`)
		u.waitToast("Assigned", false)
		if got := u.get(onBoard.ID); got.Assignee != owner {
			u.Errorf("«Assign to me»: исполнитель %q", got.Assignee)
		}
	})
}
