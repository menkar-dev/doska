//go:build ui

package main

import (
	"os"
	"testing"
)

// DOSKA-157: на доске нет общей панели Backlog и кнопки к ней; сетка занимает всю ширину.
func TestBrowserBoardHasNoBacklogPanelDOSKA157(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Без панели", laneStatuses, nil)
		u.projectWithWorkflow("nb", "No panel", wf)
		a := u.task("nb", "Ready card", map[string]any{"status": "ready", "estimate": 2})
		u.task("nb", "Backlog item", map[string]any{"estimate": 3})
		epic := u.task("nb", "Epic", map[string]any{"type": "epic"})
		u.task("nb", "In epic", map[string]any{"parent": epic.ID, "status": "ready"})
		u.login()
		u.viewport(1440, 900)

		const gone = `document.querySelectorAll('.yt-backlog,[data-backlog-panel],[data-backlog-toggle],[data-backlog-row],input[name=bq],[data-col="panel:backlog"]').length`
		for _, dark := range []bool{false, true} {
			u.dark(dark)
			for _, mode := range []string{"none", "epic", "assignee"} {
				// Старые значения из прежних версий не должны ничего ломать.
				u.open("/?project=nb&sprint=&lanes=" + mode)
				u.js(`localStorage.setItem("tb.board.backlog","1"); localStorage.setItem("tb.board.cols", JSON.stringify(["panel:backlog"]))`, nil)
				u.open("/?project=nb&sprint=&lanes=" + mode)
				u.wait(mode+": доска", u.inCol(a.ID, "ready"))
				if n := u.jsInt(gone); n != 0 {
					u.Errorf("%s: на доске осталось элементов панели: %d", mode, n)
				}
				if u.jsBool(`document.querySelector(".yt-wrap").classList.contains("nobacklog")`) {
					u.Errorf("%s: у сетки класс nobacklog", mode)
				}
				if d := u.jsInt(`Math.round(document.querySelector(".yt-wrap").getBoundingClientRect().width - document.querySelector(".board").getBoundingClientRect().width)`); d > 2 {
					u.Errorf("%s: доска уже контейнера на %d px", mode, d)
				}
				if n := u.count(".colh.collapsed"); n != 0 {
					u.Errorf("%s: свёрнутых колонок %d", mode, n)
				}
				if dir := os.Getenv("DOSKA157_SHOTS"); dir != "" && mode == "none" {
					name := "light"
					if dark {
						name = "dark"
					}
					u.shot(dir+"/"+name+".png", 1440)
				}
			}
		}
	})
}
