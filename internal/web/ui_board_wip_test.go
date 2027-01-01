//go:build ui

package web

import (
	"strings"
	"testing"
)

func TestBrowserBoardWIPOver(t *testing.T) {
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
		if u.jsBool(`getComputedStyle(document.querySelector('.colh[data-col="doing"]')).backgroundColor === getComputedStyle(document.querySelector('.colh[data-col="ready"]')).backgroundColor`) {
			u.Errorf("an exceeded limit is not red")
		}
		// The red frame must not overlap the status strip of the header.
		if sh := u.jsStr(`getComputedStyle(document.querySelector('.colh[data-col="doing"]')).boxShadow`); sh != u.jsStr(`getComputedStyle(document.querySelector('.colh[data-col="ready"]')).boxShadow`) {
			u.Errorf("у шапки сверх лимита своя обводка: %q", sh)
		}
		// A limit is not a ban.
		c := u.task("wip", "Four", map[string]any{"status": "ready"})
		u.refreshMark()
		u.api("PATCH", "/api/tasks/"+id(c.ID), map[string]any{"status": "doing"}, nil)
		u.waitRefreshed("колонка сверх лимита")
		u.wait("3 / 1", `document.querySelector('.colh[data-col="doing"] .n').textContent.trim() === "3 / 1"`)
	})
}

// Each project has its own limit: two projects at theirs are not over it together.
func TestBrowserWIPOfAllProjects(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("WIP", laneStatuses, nil)
		u.projectWithWorkflow("one", "One", wf)
		u.projectWithWorkflow("two", "Two", wf)
		a := u.task("one", "A", map[string]any{"status": "doing"})
		u.task("two", "B", map[string]any{"status": "doing", "type": "bug"})
		u.login()
		const head = `document.querySelector('.colh[data-col="doing"]')`
		u.open("/?sprint=")
		u.wait("доска", u.inCol(a.ID, "doing"))
		if got := u.text(`.colh[data-col="doing"] .n`); got != "2 / 2" || u.jsBool(head+`.classList.contains("over")`) {
			u.Errorf("both at the limit: %q", got)
		}
		u.task("one", "C", map[string]any{"status": "doing"})
		for _, path := range []string{"/?sprint=", "/?sprint=&jql=type+%3D+bug"} {
			u.open(path)
			u.wait("red", head+`?.classList.contains("over")`)
			if hint := u.jsStr(head + `.querySelector(".n").title`); !strings.Contains(hint, "One, 2") || strings.Contains(hint, "Two") {
				u.Errorf("%s: who is over: %q", path, hint)
			}
		}
	})
}
