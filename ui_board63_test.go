//go:build ui

package main

import "testing"

// DOSKA-63: «n / лимит» в заголовке, превышение — рамкой и числом, у колонки
// без лимита просто «n».
func TestBrowserBoardWIPOverDOSKA63(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("WIP", laneStatuses, nil)
		u.projectWithWorkflow("wip", "WIP", wf)
		a := u.task("wip", "One", map[string]any{"status": "doing"})
		u.task("wip", "Two", map[string]any{"status": "doing"})
		u.task("wip", "Three", map[string]any{"status": "ready"})
		u.login()
		u.open("/?project=wip&sprint=")
		u.wait("доска", u.inCol(a.ID, "doing"))
		if got := u.text(`.colh[data-col="doing"] .n`); got != "2 / 1" {
			u.Errorf("счётчик колонки с лимитом: %q, ждали «2 / 1»", got)
		}
		if got := u.text(`.colh[data-col="ready"] .n`); got != "1" {
			u.Errorf("счётчик колонки без лимита: %q, ждали «1»", got)
		}
		if !u.jsBool(`document.querySelector('.colh[data-col="doing"]').classList.contains("over")`) || u.jsBool(`document.querySelector('.colh[data-col="ready"]').classList.contains("over")`) {
			u.Errorf("рамка превышения стоит не там")
		}
		bad := u.jsStr(`getComputedStyle(document.documentElement).getPropertyValue("--bad").trim()`)
		if col := u.jsStr(`getComputedStyle(document.querySelector('.colh[data-col="doing"] .n')).color`); bad == "" || col == u.jsStr(`getComputedStyle(document.querySelector('.colh[data-col="ready"] .n')).color`) {
			u.Errorf("число превышения не выделено цветом: %q (--bad %q)", col, bad)
		}
		// Без красной рамки поверх шапки (владелец 04.12: рамка налезала на полосу статуса) — только фон и число.
		if sh := u.jsStr(`getComputedStyle(document.querySelector('.colh[data-col="doing"]')).boxShadow`); sh != u.jsStr(`getComputedStyle(document.querySelector('.colh[data-col="ready"]')).boxShadow`) {
			u.Errorf("у шапки сверх лимита своя обводка: %q", sh)
		}
		// Лимит не запрет: карточку можно положить сверх него.
		c := u.task("wip", "Four", map[string]any{"status": "ready"})
		u.refreshMark()
		u.api("PATCH", "/api/tasks/"+id(c.ID), map[string]any{"status": "doing"}, nil)
		u.waitRefreshed("колонка сверх лимита")
		u.wait("3 / 1", `document.querySelector('.colh[data-col="doing"] .n').textContent.trim() === "3 / 1"`)
	})
}
