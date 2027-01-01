//go:build ui

package web

import (
	"fmt"
	"testing"
)

func TestBrowserBoardDragSeveralCards(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		u.login()
		u.open("/")
		card := func(n int64) string { return `.card[data-id="` + id(n) + `"]` }
		col := func(st string) string { return `.col[data-drop-status="` + st + `"]` }
		tickBoth := func() {
			u.wait("карточки", `!!document.querySelector(`+jsq(card(w.wip.ID))+`)`)
			for _, n := range []int64{w.todo.ID, w.wip.ID} {
				u.js(`document.querySelector(`+jsq(card(n)+" input.pick")+`).click()`, nil)
			}
		}
		status := func(n int64, want string) {
			if got := u.get(n); got.Status != want {
				u.Errorf("%s: %s, ждали %s", got.Title, got.Status, want)
			}
		}
		tickBoth()
		u.dragStart(card(w.todo.ID))
		if n := u.jsInt(`document.querySelectorAll(".card.dragging").length`); n != 2 {
			u.Errorf("бледнеют %d", n)
		}
		u.dragDrop(col("review"), 0.5)
		u.waitToast(w.todo.Handle(), true)
		status(w.todo.ID, "ready")
		status(w.wip.ID, "in_progress")

		u.open("/")
		tickBoth()
		u.mvDrag(card(w.wip.ID), col("in_progress"))
		u.waitToast("State changed", false)
		status(w.todo.ID, "in_progress")

		// An unmarked one goes alone.
		u.open("/")
		tickBoth()
		u.js(`document.querySelector(`+jsq(card(w.todo.ID)+" input.pick")+`).click()`, nil)
		u.mvDrag(card(w.todo.ID), col("review"))
		u.waitToast("State changed", false)
		status(w.todo.ID, "review")
		status(w.wip.ID, "in_progress")
	})
}

func TestBrowserEpicTakesEveryPage(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 200)
		epic := u.task("alpha", "Big one", map[string]any{"type": "epic"})
		var last int64
		for i := range 55 {
			last = u.task("alpha", fmt.Sprintf("Child %d", i), map[string]any{"parent": epic.ID}).ID
		}
		u.login()
		u.open("/sprints/plan?group=epic&sprint=" + id(w.cur.ID))
		u.mvDrag(`[data-group="b:e`+id(epic.ID)+`"] .grp-h[draggable=true]`, ".sp-panel[data-plan-side=sprint] .sp-rule")
		u.waitToast("55 tasks added to Sprint 4", false)
		if got := u.get(last); got.SprintID == nil {
			u.Errorf("за обрезом страницы остались")
		}
	})
}

func TestBrowserEpicRowButtonTakesIssues(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		epic := u.task("alpha", "Big one", map[string]any{"type": "epic"})
		child := u.task("alpha", "Child", map[string]any{"parent": epic.ID})
		u.login()
		for path, sel := range map[string]string{
			"/backlog":                             mvRow(epic) + " [data-sprint-quick]",
			"/sprints/plan?sprint=" + id(w.cur.ID): mvRow(epic) + " [data-plan-add]",
		} {
			u.open(path)
			u.wait("кнопка", `!!document.querySelector(`+jsq(sel)+`)`)
			if title := u.jsStr(`document.querySelector(` + jsq(sel) + `).title`); title != "Add the issues of "+epic.Handle()+" to Sprint 4" {
				u.Errorf("%s: %q", path, title)
			}
			u.js(`document.querySelector(`+jsq(sel)+`).click()`, nil)
			u.waitToast("Sprint 4", false)
			u.inSprint(child, w.cur.ID)
			u.inSprint(epic, 0)
			u.mvUndo(child, 0)
		}
	})
}

func TestBrowserRemoveFromSprintUndo(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		u.login()
		u.open("/sprints")
		u.click(`[data-sprint-task="` + id(w.wip.ID) + `"]`)
		u.waitToast("Started work went back through To Do", false)
		u.inSprint(w.wip, 0)
		u.mvUndo(w.wip, w.cur.ID)
		if got := u.get(w.wip.ID); got.Status != "in_progress" {
			u.Errorf("после Undo статус: %s", got.Status)
		}
	})
}

func TestBrowserBulkUndoSkipsUntouched(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		u.login()
		u.open("/sprints")
		tick(u, w.todo, w.b2)
		u.toSprint("Sprint 4", "Sprint 4")
		u.inSprint(w.b2, w.cur.ID)
		u.mvUndo(w.b2, 0)
		u.inSprint(w.todo, w.cur.ID)
	})
}
