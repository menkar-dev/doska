//go:build ui

package main

import (
	"strings"
	"testing"
)

// Review r6 (S3, S4, S5, N4): запомненные дорожки приходят от сервера без
// перезагрузки страницы, подпись «Cards» не нажимает S, фокус не теряется при
// сворачивании колонки, свёрнутая дорожка эпиков не сворачивает «Unassigned».
func TestBrowserBoardPrefsAndFocusR6(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Дорожки", laneStatuses, nil)
		u.projectWithWorkflow("r6", "R6", wf)
		epic := u.task("r6", "Epic one", map[string]any{"type": "epic"})
		a := u.task("r6", "Child", map[string]any{"parent": epic.ID, "status": "ready"})
		u.task("r6", "Loose", map[string]any{"status": "ready"})
		u.login()
		u.open("/?project=r6&sprint=")
		u.wait("доска", u.inCol(a.ID, "ready"))

		// S5: щелчок по тексту подписи не нажимает первую кнопку группы.
		u.js(`document.querySelector(".yt-lbl:nth-of-type(2), .yt-tools > .yt-lbl:last-child").click()`, nil)
		if u.jsBool(`document.querySelector('button[data-size="s"]').classList.contains("on")`) || u.jsStr(`localStorage.getItem("tb.board.size") || ""`) != "" {
			u.Errorf("щелчок по слову «Cards» выбрал размер S")
		}
		if u.count("label .yt-seg") != 0 {
			u.Errorf("группа кнопок внутри <label>")
		}

		// S3: режим дорожек запомнен кукой — открытие без lanes отдаёт его сразу, без редиректа.
		u.nav(func() { u.click(`.yt-seg a[data-lanes="epic"]`) })
		u.open("/?project=r6&sprint=")
		u.wait("дорожки по эпикам", `document.querySelector(".board").dataset.lanes === "epic" && !!document.querySelector(".yt-lane")`)
		if strings.Contains(u.url(), "lanes=") {
			u.Errorf("страница перезагрузила себя с lanes в адресе: %s", u.url())
		}

		// N4: свёрнутая «Uncategorized» эпик-режима не трогает «Unassigned» режима исполнителей.
		u.clickJS(`[data-lane-toggle="uncat"]`)
		u.wait("свёрнута", `document.querySelector('.yt-lane[data-lane="uncat"]').classList.contains("collapsed")`)
		u.nav(func() { u.click(`.yt-seg a[data-lanes="assignee"]`) })
		u.wait("дорожки исполнителей", `document.querySelector(".board").dataset.lanes === "assignee"`)
		if u.jsBool(`document.querySelector('.yt-lane[data-lane="uncat"]').classList.contains("collapsed")`) {
			u.Errorf("«Unassigned» свёрнута вместе с «Uncategorized cards»")
		}

		// S4: фокус переходит на парную кнопку заголовка колонки.
		u.js(`document.querySelector('.colh[data-col="ready"] .cc').focus()`, nil)
		u.clickJS(`.colh[data-col="ready"] .cc`)
		u.wait("фокус на .vt", `document.activeElement === document.querySelector('.colh[data-col="ready"] .vt')`)
		if v := u.jsStr(`document.querySelector('.colh[data-col="ready"] .vt').getAttribute("aria-expanded")`); v != "false" {
			u.Errorf("aria-expanded у .vt: %q", v)
		}
		u.clickJS(`.colh[data-col="ready"] .vt`)
		u.wait("фокус на .cc", `document.activeElement === document.querySelector('.colh[data-col="ready"] .cc')`)
	})
}
