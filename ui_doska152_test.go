//go:build ui

package main

import (
	"fmt"
	"os"
	"testing"
)

// DOSKA-152: панель бэклога сворачивается кнопкой ‹ шапки, как колонка статуса:
// во всех режимах дорожек и в тёмной теме, состояние помнится, колонки и дорожки не задеты.
func TestBrowserBacklogCollapseLikeColumnDOSKA152(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Свёртка", laneStatuses, nil)
		u.projectWithWorkflow("fold", "Fold", wf)
		a := u.task("fold", "Ready card", map[string]any{"status": "ready", "estimate": 2})
		u.task("fold", "Backlog item", map[string]any{"estimate": 3})
		epic := u.task("fold", "Epic", map[string]any{"type": "epic"})
		u.task("fold", "In epic", map[string]any{"parent": epic.ID, "status": "ready"})
		u.login()
		u.dark(true)
		u.viewport(1440, 900)

		const panel = `[data-backlog-panel]`
		const cc = panel + ` .cc[data-collapse="panel:backlog"]`
		const vt = panel + ` .vt[data-collapse="panel:backlog"]`
		isOff := `document.querySelector('` + panel + `').classList.contains("collapsed")`
		visible := func(sel string) string {
			return `(function(){var e=document.querySelector('` + sel + `');if(!e)return false;var r=e.getBoundingClientRect();return r.width>0&&r.height>0})()`
		}
		shot := func(name string) {
			if d := os.Getenv("DOSKA152_SHOTS"); d != "" {
				u.shot(d+"/"+name+".png", 1440)
			}
		}

		for _, mode := range []string{"none", "epic", "assignee"} {
			u.open("/?project=fold&sprint=&lanes=" + mode)
			u.wait(mode+": доска", u.inCol(a.ID, "ready"))
			u.js(`localStorage.removeItem("tb.board.cols")`, nil)
			u.open("/?project=fold&sprint=&lanes=" + mode)
			u.wait(mode+": доска", u.inCol(a.ID, "ready"))

			if !u.jsBool(visible(cc)) || u.jsBool(visible(vt)) {
				u.Fatalf("%s: в развёрнутой панели должна быть видна только ‹", mode)
			}
			if mode == "none" {
				shot("expanded")
			}
			u.clickJS(cc)
			u.wait(mode+": свёрнут", isOff)
			u.wait(mode+": ‹ скрыта, подпись видна", `!(`+visible(cc)+`) && `+visible(vt))
			if v := u.jsStr(`document.querySelector('` + vt + `').textContent`); v != "Backlog · 2" {
				u.Errorf("%s: подпись свёрнутой панели %q", mode, v)
			}
			if w := u.jsInt(`Math.round(document.querySelector('` + panel + `').getBoundingClientRect().width)`); w > 40 {
				u.Errorf("%s: свёрнутый бэклог шириной %d, ждали ≤ 40", mode, w)
			}
			if w := u.jsInt(`Math.round(document.querySelector(".board").getBoundingClientRect().width)`); w < 1000 {
				u.Errorf("%s: спринт не занял место: %d", mode, w)
			}
			if mode == "none" {
				shot("collapsed")
			}
			if n := u.count(".colh.collapsed:not([data-col='panel:backlog'])"); n != 0 {
				u.Errorf("%s: свёртка бэклога задела колонки: %d", mode, n)
			}

			u.open("/?project=fold&sprint=&lanes=" + mode)
			u.wait(mode+": после перезагрузки свёрнут", isOff)
			if v := u.jsStr(`document.querySelector('` + vt + `').getAttribute("aria-expanded")`); v != "false" {
				u.Errorf("%s: aria-expanded подписи после перезагрузки %q", mode, v)
			}

			u.clickJS(vt)
			u.wait(mode+": развёрнут", `!(`+isOff+`)`)
			if !u.jsBool(visible(cc)) {
				u.Errorf("%s: ‹ не вернулась", mode)
			}
		}

		// Колонка и бэклог независимы в обе стороны.
		u.open("/?project=fold&sprint=&lanes=epic")
		u.wait("доска", u.inCol(a.ID, "ready"))
		u.clickJS(`.board .colh[data-col="ready"] .cc`)
		u.wait("колонка свёрнута", `document.querySelector('.board .colh[data-col="ready"]').classList.contains("collapsed")`)
		if u.jsBool(isOff) {
			u.Errorf("свёртка колонки свернула бэклог")
		}
		u.clickJS(cc)
		u.wait("бэклог свёрнут", isOff)
		u.clickJS(vt)
		u.wait("бэклог развёрнут", `!(`+isOff+`)`)
		if !u.jsBool(`document.querySelector('.board .colh[data-col="ready"]').classList.contains("collapsed")`) {
			u.Errorf("разворот бэклога развернул колонку")
		}

		// Дорожка не задевает бэклог.
		u.clickJS(fmt.Sprintf(`[data-lane-toggle="e%d"]`, epic.ID))
		u.wait("дорожка свёрнута", `document.querySelector(".yt-lane.collapsed") !== null`)
		if u.jsBool(isOff) {
			u.Errorf("свёртка дорожки свернула бэклог")
		}
	})
}
