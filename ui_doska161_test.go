//go:build ui

package main

import (
	"fmt"
	"os"
	"testing"
)

// панель Backlog управляется настройкой проекта; шапка панели вплотную к списку, как у колонки.
func TestBrowserBacklogPanelSettingDOSKA161(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Панель", laneStatuses, nil)
		u.projectWithWorkflow("pa", "Pa", wf)
		u.projectWithWorkflow("pb", "Pb", wf)
		ready := u.task("pa", "Ready card", map[string]any{"status": "ready"})
		for i := 0; i < 40; i++ {
			u.task("pa", fmt.Sprintf("Backlog item %d", i), nil)
		}
		u.login()
		u.viewport(1440, 900)

		const panel = `[data-backlog-panel]`
		has := func() bool { return u.jsBool(`document.querySelector('` + panel + `') !== null`) }
		shot := func(name string) {
			if d := os.Getenv("DOSKA161_SHOTS"); d != "" {
				u.shot(d+"/"+name+".png", 1440)
			}
		}

		// Шапка вплотную: верх шапки == верх содержимого панели (внутри рамки), и после прокрутки тоже;
		// у шапки колонки статуса тот же зазор.
		gap := func(sel string) int {
			return u.jsInt(`(function(){var p=document.querySelector('` + sel + `'),h=p.querySelector(".colh");
				return Math.round((h.getBoundingClientRect().top-p.getBoundingClientRect().top-p.clientTop)*10)})()`)
		}
		for _, dark := range []bool{false, true} {
			u.dark(dark)
			th := "light"
			if dark {
				th = "dark"
			}
			u.open("/?project=pa&sprint=&lanes=none")
			u.js(`localStorage.removeItem("tb.board.cols")`, nil)
			u.open("/?project=pa&sprint=&lanes=none")
			u.wait("доска", u.inCol(ready.ID, "ready"))
			if u.jsInt(`document.querySelector('`+panel+`').scrollHeight-document.querySelector('`+panel+`').clientHeight`) < 100 {
				u.Fatalf("панель не прокручивается — тест ничего не проверяет")
			}
			if g := gap(panel); g != 0 {
				u.Errorf("%s: щель над шапкой панели %d/10 px", th, g)
			}
			u.js(`document.querySelector('`+panel+`').scrollTop = 300`, nil)
			if g := gap(panel); g != 0 {
				u.Errorf("%s: после прокрутки щель над шапкой панели %d/10 px", th, g)
			}
			if g, c := gap(panel), u.jsInt(`(function(){var b=document.querySelector(".board"),h=b.querySelector(".colh");return Math.round((h.getBoundingClientRect().top-b.getBoundingClientRect().top-b.clientTop)*10)})()`); g != c {
				u.Errorf("%s: шапка панели %d, шапка колонки %d", th, g, c)
			}
			u.js(`document.querySelector('`+panel+`').scrollTop = 0`, nil)
			shot("expanded-" + th)
			u.clickJS(panel + ` .cc`)
			u.wait("свёрнут", `document.querySelector('`+panel+`').classList.contains("collapsed")`)
			if g := gap(panel); g != 0 {
				u.Errorf("%s: свёрнутая панель, щель %d/10 px", th, g)
			}
			shot("collapsed-" + th)
			u.clickJS(panel + ` .vt`)
			u.wait("развёрнут", `!document.querySelector('`+panel+`').classList.contains("collapsed")`)
		}
		u.dark(false)

		// По умолчанию включено; выключенный проект — ни панели, ни ‹ во всех режимах дорожек.
		var cfg struct {
			ShowBacklog bool `json:"show_backlog"`
		}
		u.api("GET", "/api/projects/pa/board", nil, &cfg)
		if !cfg.ShowBacklog {
			u.Fatalf("по умолчанию панель должна быть включена")
		}
		u.api("PUT", "/api/projects/pa/board", map[string]any{"show_backlog": false}, nil)
		for _, mode := range []string{"none", "epic", "assignee"} {
			u.open("/?project=pa&sprint=&lanes=" + mode)
			u.wait(mode+": доска", u.inCol(ready.ID, "ready"))
			if has() || u.count(`[data-collapse="panel:backlog"]`) != 0 || u.count("[data-backlog-toggle]") != 0 {
				u.Errorf("%s: панель или её кнопки остались при выключенной настройке", mode)
			}
			if !u.jsBool(`document.querySelector(".yt-wrap").classList.contains("nobacklog")`) {
				u.Errorf("%s: доска не заняла место панели", mode)
			}
		}

		// «All projects»: хотя бы у одного включено — панель есть; у всех выключено — нет.
		u.open("/?sprint=&lanes=none")
		u.wait("доска всех", `document.querySelector(".board") !== null`)
		if !has() {
			u.Errorf("All projects: у pb включено, панели нет")
		}
		u.api("PUT", "/api/projects/pb/board", map[string]any{"show_backlog": false}, nil)
		u.open("/?sprint=&lanes=none")
		u.wait("доска всех", `document.querySelector(".board") !== null`)
		if has() {
			u.Errorf("All projects: у всех выключено, панель осталась")
		}

		// Переключатель на странице проекта: сохраняется кнопкой секции.
		u.open("/settings/projects/pa")
		box := `input[data-board-backlog="pa"]`
		u.wait("настройка загружена", `document.querySelector('`+box+`') && !document.querySelector('`+box+`').checked`)
		u.clickJS(box)
		u.wait("секция помечена", `document.querySelector("#board [data-state]").classList.contains("dirty")`)
		u.click("[data-board-save]")
		u.waitToast("Board setting saved", false)
		u.wait("состояние Saved", `/^Saved \d/.test(document.querySelector("#board [data-state]").textContent)`)
		u.open("/?project=pa&sprint=&lanes=none")
		u.wait("панель вернулась", `document.querySelector('`+panel+`') !== null`)
	})
}
