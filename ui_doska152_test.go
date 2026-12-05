//go:build ui

package main

import "testing"

// DOSKA-152: секция бэклога сворачивается треугольником, состояние помнится и
// не пересекается с состоянием колонок.
func TestBrowserBoardBacklogCollapseDOSKA152(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Свёртка", laneStatuses, nil)
		u.projectWithWorkflow("fold", "Fold", wf)
		a := u.task("fold", "Ready card", map[string]any{"status": "ready", "estimate": 2})
		u.task("fold", "Backlog item", map[string]any{"estimate": 3})
		u.login()
		u.open("/?project=fold&sprint=")
		u.wait("доска", u.inCol(a.ID, "ready"))

		const panel = `[data-backlog-panel]`
		const tw = panel + ` [data-lane-toggle="panel:backlog"]`
		shown := `document.querySelector('` + panel + ` [data-backlog-list]').offsetParent !== null`
		if v := u.jsStr(`document.querySelector('` + tw + `').getAttribute("aria-expanded")`); v != "true" {
			u.Errorf("развёрнутая секция: aria-expanded=%q", v)
		}

		u.clickJS(tw)
		u.wait("бэклог свёрнут", `!(`+shown+`)`)
		if h := u.text(panel + " h2"); h == "" || !u.jsBool(`/1 issues/.test(document.querySelector('`+panel+` h2').textContent)`) {
			u.Errorf("заголовок свёрнутой секции без счётчика: %q", h)
		}
		if v := u.jsStr(`document.querySelector('` + tw + `').getAttribute("aria-expanded")`); v != "false" {
			u.Errorf("свёрнутая секция: aria-expanded=%q", v)
		}
		if n := u.count(".colh.collapsed"); n != 0 {
			u.Errorf("свёртка бэклога задела колонки: %d", n)
		}

		u.open("/?project=fold&sprint=")
		u.wait("после перезагрузки свёрнут", `document.querySelector('`+panel+`').classList.contains("collapsed")`)

		// Колонка не трогает бэклог.
		u.clickJS(`.colh .cc`)
		u.wait("колонка свёрнута", `document.querySelector(".colh.collapsed") !== null`)
		if !u.jsBool(`document.querySelector('` + panel + `').classList.contains("collapsed")`) {
			u.Errorf("свёртка колонки развернула бэклог")
		}

		u.clickJS(tw)
		u.wait("бэклог развёрнут", shown)
		if u.count(".colh.collapsed") != 1 {
			u.Errorf("разворот бэклога задел колонки")
		}
	})
}
