//go:build ui

package web

import (
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
)

func (u *U) planRow(taskID int64) string {
	return `li.sp-row[data-id="` + id(taskID) + `"]`
}

// The harness mouse has no modifiers.
func (u *U) shiftClick(sel string) {
	u.js(`document.querySelector(`+jsq(sel)+`).dispatchEvent(new MouseEvent("click", {bubbles: true, shiftKey: true}))`, nil)
}

func TestBrowserPlanAddOneClick(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		u.login()
		u.open("/sprints/plan")
		u.click(u.planRow(w.b1.ID) + " button[data-plan-add]")
		u.waitToast("→ Sprint 4 (Backlog → To Do)", false)
		if got := u.get(w.b1.ID); got.SprintID == nil || *got.SprintID != w.cur.ID || got.Status != "ready" {
			u.Errorf("после добавления: %v %s", got.SprintID, got.Status)
		}
		u.wait("строка перешла в спринт", `!document.querySelector(`+jsq(`.sp-panel[data-plan-side=backlog] `+u.planRow(w.b1.ID))+`) && !!document.querySelector(`+jsq(`.sp-panel[data-plan-side=sprint] `+u.planRow(w.b1.ID))+`)`)
		u.wait("фокус на соседней строке", `!!document.activeElement.closest("li") && document.activeElement.closest("li").dataset.id === `+jsq(id(w.b2.ID)))
	})
}

func TestBrowserPlanRemoveToBacklog(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		u.login()
		u.open("/sprints/plan")
		u.click(u.planRow(w.todo.ID) + " button[data-plan-remove]")
		u.waitToast("left Sprint 4 and is back in Backlog (To Do → Backlog)", false)
		if got := u.get(w.todo.ID); got.SprintID != nil || got.Status != "backlog" {
			u.Errorf("после снятия: %v %s", got.SprintID, got.Status)
		}
	})
}

func TestBrowserPlanRemoveStartedRefused(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		u.patch(w.wip.ID, map[string]any{"status": "review"}) // from here there is no step to To Do
		u.login()
		u.open("/sprints/plan")
		btn := u.planRow(w.wip.ID) + " button[data-plan-remove]"
		if !u.jsBool(`(() => { const b = document.querySelector(` + jsq(btn) + `); return b.disabled && b.title.includes("no way back through To Do"); })()`) {
			u.Errorf("у начатой кнопка должна быть отключена с подсказкой")
		}
		if !u.jsBool(`document.querySelector(` + jsq(u.planRow(w.done.ID)+" button[data-plan-remove]") + `).title.includes("Done tasks stay")`) {
			u.Errorf("у сделанной нет подсказки")
		}
		if code, body := u.apiStatus("POST", "/api/sprints/"+id(w.cur.ID)+"/plan", map[string]any{"remove": []int64{w.wip.ID}}); code != 400 || !strings.Contains(string(body), "To Do first") {
			u.Errorf("API: %d %s", code, body)
		}
		u.patch(w.todo.ID, map[string]any{"status": "in_progress"})
		u.patch(w.todo.ID, map[string]any{"status": "review"})
		u.click(u.planRow(w.todo.ID) + " button[data-plan-remove]")
		u.waitToast("Nothing changed. "+u.get(w.todo.ID).Key+": ", true)
		if got := u.get(w.todo.ID); got.SprintID == nil {
			u.Errorf("задача вышла из спринта вопреки отказу")
		}
	})
}

func TestBrowserPlanMultiselect(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, true, 12)
		u.login()
		u.open("/sprints/plan")
		box := func(taskID int64) string { return u.planRow(taskID) + " input.pick" }
		u.click(box(w.b1.ID))
		u.click(box(w.b2.ID))
		u.wait("панель выбора", `!document.querySelector("[data-plan-bar]").hidden && document.querySelector("[data-plan-count]").textContent === "2 selected · 8 SP"`)
		// Capacity 12, velocity 5.
		u.wait("штриховка и предупреждение", `!document.querySelector(".cap-bar i.add").hidden && document.querySelector("[data-cap-warn]").textContent.includes("With the 2 selected: 14 / 12 SP, 2 over capacity and 9 over velocity")`)
		u.click(box(w.todo.ID))
		u.wait("одна сторона", `document.querySelectorAll("input.pick:checked").length === 1 && document.querySelector("[data-cap-add]").parentElement.hidden`)
		u.key("Escape")
		u.wait("Esc снял выбор", `document.querySelectorAll("input.pick:checked").length === 0 && document.querySelector("[data-plan-bar]").hidden`)
		u.click(box(w.b1.ID))
		u.shiftClick(box(w.b3.ID))
		u.wait("диапазон", `document.querySelector("[data-plan-count]").textContent === "3 selected · 8 SP"`)
		u.key("Escape")
		u.key("j")
		u.key("x")
		u.wait("x отметил", `document.querySelectorAll("input.pick:checked").length === 1`)
		u.key("x")
		u.wait("x снял", `document.querySelectorAll("input.pick:checked").length === 0`)
		u.click(box(w.b1.ID))
		u.shiftClick(box(w.b3.ID))
		u.click("[data-plan-bulk-add]")
		u.waitToast("3 tasks added to Sprint 4", false)
		for _, tk := range []*service.TaskDTO{w.b1, w.b2, w.b3} {
			if got := u.get(tk.ID); got.SprintID == nil || *got.SprintID != w.cur.ID || got.Status != "ready" {
				u.Errorf("%s: %v %s", tk.Title, got.SprintID, got.Status)
			}
		}
	})
}

func TestBrowserPlanPicker(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, true, 12)
		u.login()
		u.open("/sprints/plan")
		u.click(u.planRow(w.b1.ID) + " button[data-sprint-pick]")
		u.wait("выбор открыт", `!!document.activeElement.matches(".combo input[role=combobox]")`)
		if g := u.jsStr(`[...document.querySelectorAll(".combo [role=option] > span")].map((o) => o.textContent).join(",")`); g != "Sprint 4,Sprint 5,Next sprint" {
			u.Errorf("варианты (без закрытого): %q", g)
		}
		u.key("ArrowDown")
		u.key("Enter")
		u.waitToast("→ Sprint 5", false)
		if got := u.get(w.b1.ID); got.SprintID == nil || *got.SprintID != w.next.ID || got.Status != "ready" {
			u.Errorf("в Sprint 5: %v %s", got.SprintID, got.Status)
		}
		u.js(`document.activeElement.blur()`, nil) // j of keys.js does not work on a button
		u.key("j")
		u.key("Shift+A")
		u.wait("выбор открыт", `!!document.activeElement.matches(".combo input[role=combobox]")`)
		u.key("Enter")
		u.waitToast("→ Sprint 4", false)
		if got := u.get(w.b2.ID); got.SprintID == nil || *got.SprintID != w.cur.ID {
			u.Errorf("b2: %v", got.SprintID)
		}
	})
}

func TestBrowserPlanUndo(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		u.login()
		u.open("/sprints/plan")
		if r := u.jsStr(`document.getElementById("toast").getAttribute("role")`); r != "status" {
			u.Errorf("тост без role=status: %q", r)
		}
		u.click(u.planRow(w.todo.ID) + " button[data-plan-remove]")
		u.wait("Undo в тосте", `!!document.querySelector("#toast .toast-undo")`)
		u.click("#toast .toast-undo")
		u.waitToast("Undone", false)
		if got := u.get(w.todo.ID); got.SprintID == nil || *got.SprintID != w.cur.ID || got.Status != "ready" {
			u.Errorf("после Undo снятия: %v %s", got.SprintID, got.Status)
		}
		u.wait("перерисовка", `!!document.querySelector(`+jsq(`.sp-panel[data-plan-side=backlog] `+u.planRow(w.b1.ID)+" button[data-plan-add]")+`)`)
		u.click(u.planRow(w.b1.ID) + " button[data-plan-add]")
		u.wait("Undo в тосте", `!!document.querySelector("#toast .toast-undo")`)
		u.js(`document.activeElement.blur()`, nil)
		u.key("Ctrl+Z")
		u.waitToast("Undone", false)
		if got := u.get(w.b1.ID); got.SprintID != nil || got.Status != "backlog" {
			u.Errorf("после Ctrl+Z: %v %s", got.SprintID, got.Status)
		}
		u.wait("перерисовка", `!!document.querySelector(`+jsq(u.planRow(w.b1.ID)+" input.pick")+`)`)
		u.click(u.planRow(w.b1.ID) + " input.pick")
		u.click(u.planRow(w.b2.ID) + " input.pick")
		u.click("[data-plan-bulk-add]")
		u.wait("Undo в тосте", `!!document.querySelector("#toast .toast-undo")`)
		u.click("#toast .toast-undo")
		u.waitToast("Undone", false)
		for _, tk := range []*service.TaskDTO{w.b1, w.b2} {
			if got := u.get(tk.ID); got.SprintID != nil || got.Status != "backlog" {
				u.Errorf("%s после Undo группы: %v %s", tk.Title, got.SprintID, got.Status)
			}
		}
		u.wait("перерисовка", `[`+id(w.b1.ID)+`, `+id(w.b2.ID)+`].every((n) => document.querySelector(".sp-panel[data-plan-side=backlog] li[data-id='" + n + "']"))`)
		u.click(u.planRow(w.b3.ID) + " button[data-plan-add]")
		u.wait("Undo в тосте", `!!document.querySelector("#toast .toast-undo")`)
		u.patch(w.b3.ID, map[string]any{"title": "Changed meanwhile"})
		u.click("#toast .toast-undo")
		u.wait("отказ 409 показан", `document.getElementById("toast").classList.contains("bad")`)
		if got := u.get(w.b3.ID); got.SprintID == nil {
			u.Errorf("Undo прошёл вопреки 409")
		}
	})
}

func TestBrowserPlanUndoGroupAtomicR5S7(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		u.login()
		u.open("/sprints/plan")
		u.click(u.planRow(w.b1.ID) + " input.pick")
		u.click(u.planRow(w.b2.ID) + " input.pick")
		u.click("[data-plan-bulk-add]")
		u.wait("Undo в тосте", `!!document.querySelector("#toast .toast-undo")`)
		u.patch(w.b2.ID, map[string]any{"title": "Changed meanwhile"}) // the second one was changed
		u.click("#toast .toast-undo")
		u.wait("отказ 409 показан", `document.getElementById("toast").classList.contains("bad")`)
		for _, tk := range []*service.TaskDTO{w.b1, w.b2} {
			if got := u.get(tk.ID); got.SprintID == nil || *got.SprintID != w.cur.ID {
				u.Errorf("%s: часть группы откатилась (%v), хотя пакет должен быть всё или ничего", tk.Title, got.SprintID)
			}
		}
		u.wait("перечитано", `!document.querySelector(`+jsq(planRowSel+`[data-id="`+id(w.b1.ID)+`"]`)+`) && !!document.querySelector(`+jsq(sprintRowSel+`[data-id="`+id(w.b2.ID)+`"]`)+`)`)
	})
}
