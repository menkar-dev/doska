//go:build ui

package main

import (
	"fmt"
	"os"
	"testing"
)

// DOSKA-152: секция бэклога сворачивается треугольником, состояние помнится и
// не пересекается с состоянием колонок.
func TestBrowserBoardBacklogCollapseDOSKA152(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Свёртка", laneStatuses, nil)
		u.projectWithWorkflow("fold", "Fold", wf)
		a := u.task("fold", "Ready card", map[string]any{"status": "ready", "estimate": 2})
		u.task("fold", "Backlog item", map[string]any{"estimate": 3})
		epic := u.task("fold", "Epic", map[string]any{"type": "epic"})
		u.task("fold", "In epic", map[string]any{"parent": epic.ID, "status": "ready"})
		u.login()
		u.viewport(1440, 900)
		u.open("/?project=fold&sprint=")
		u.wait("доска", u.inCol(a.ID, "ready"))
		u.nav(func() { u.click(`.yt-seg a[data-lanes="epic"]`) })

		const panel = `[data-backlog-panel]`
		const tw = panel + ` [data-lane-toggle="panel:backlog"]`
		shown := `document.querySelector('` + panel + ` [data-backlog-list]').offsetParent !== null`
		if v := u.jsStr(`document.querySelector('` + tw + `').getAttribute("aria-expanded")`); v != "true" {
			u.Errorf("развёрнутая секция: aria-expanded=%q", v)
		}

		u.clickJS(tw)
		u.wait("бэклог свёрнут", `!(`+shown+`)`)
		for _, sel := range []string{panel + " h2 .bl-t", panel + " h2 span"} {
			if !u.jsBool(`(function(){var r=document.querySelector('` + sel + `').getBoundingClientRect();return r.width>0&&r.height>0})()`) {
				u.Errorf("%s не виден в свёрнутой секции", sel)
			}
		}
		if h := u.text(panel + " h2 span"); h != "2 issues · 3 SP" {
			u.Errorf("счётчик свёрнутой секции: %q", h)
		}
		if w := u.jsInt(`Math.round(document.querySelector('` + panel + `').getBoundingClientRect().width)`); w > 40 {
			u.Errorf("свёрнутый бэклог шириной %d, ждали ≤ 40", w)
		}
		if w := u.jsInt(`Math.round(document.querySelector(".board").getBoundingClientRect().width)`); w < 1000 {
			u.Errorf("спринт не занял освободившееся место: %d", w)
		}
		if p := os.Getenv("DOSKA152_SHOT"); p != "" {
			u.shot(p, 1440)
		}
		if n := u.count(".yt-lane.collapsed"); n != 0 {
			u.Errorf("свёртка бэклога задела дорожки: %d", n)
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

		// Дорожка не трогает бэклог (общий список lanes-off).
		u.clickJS(fmt.Sprintf(`[data-lane-toggle="e%d"]`, epic.ID))
		u.wait("дорожка свёрнута", `document.querySelector(".yt-lane.collapsed") !== null`)
		if !u.jsBool(`document.querySelector('` + panel + `').classList.contains("collapsed")`) {
			u.Errorf("свёртка дорожки развернула бэклог")
		}
		u.clickJS(tw)
		u.wait("бэклог развёрнут", shown)
		if u.count(".yt-lane.collapsed") != 1 {
			u.Errorf("разворот бэклога задел дорожки")
		}
		if u.count(".colh.collapsed") != 1 {
			u.Errorf("разворот бэклога задел колонки")
		}
	})
}
