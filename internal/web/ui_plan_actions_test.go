//go:build ui

package web

// UI-тесты действий на экране планирования.

import (
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
)

func (u *U) planRow(taskID int64) string {
	return `li.sp-row[data-id="` + id(taskID) + `"]`
}

// shiftClick — щелчок с зажатым Shift по галке (мышь в harness без модификаторов).
func (u *U) shiftClick(sel string) {
	u.js(`document.querySelector(`+jsq(sel)+`).dispatchEvent(new MouseEvent("click", {bubbles: true, shiftKey: true}))`, nil)
}

// plan_add_one_click: «→ Sprint 4» — задача уходит в спринт и становится To Do;
// фокус возвращается на соседнюю строку.
func TestBrowserPlanAddOneClickDOSKA50(t *testing.T) {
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

// plan_remove_to_backlog: «↩ Backlog» у To Do возвращает задачу в Backlog.
func TestBrowserPlanRemoveToBacklogDOSKA50(t *testing.T) {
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

// plan_remove_started_refused: начатая и сделанная не уходят — кнопка отключена с
// подсказкой, API отвечает 400; устаревшая страница показывает отказ сервера по
// задаче.
func TestBrowserPlanRemoveStartedRefusedDOSKA50(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		u.login()
		u.open("/sprints/plan")
		btn := u.planRow(w.wip.ID) + " button[data-plan-remove]"
		if !u.jsBool(`(() => { const b = document.querySelector(` + jsq(btn) + `); return b.disabled && b.title.includes("move it to To Do first"); })()`) {
			u.Errorf("у начатой кнопка должна быть отключена с подсказкой")
		}
		if !u.jsBool(`document.querySelector(` + jsq(u.planRow(w.done.ID)+" button[data-plan-remove]") + `).title.includes("Done tasks stay")`) {
			u.Errorf("у сделанной нет подсказки")
		}
		if code, body := u.apiStatus("POST", "/api/sprints/"+id(w.cur.ID)+"/plan", map[string]any{"remove": []int64{w.wip.ID}}); code != 400 || !strings.Contains(string(body), "To Do first") {
			u.Errorf("API: %d %s", code, body)
		}
		// Страница устарела: To Do успела стать In Progress. Щелчок — отказ сервера с причиной по задаче.
		u.patch(w.todo.ID, map[string]any{"status": "in_progress"})
		u.click(u.planRow(w.todo.ID) + " button[data-plan-remove]")
		u.waitToast("Nothing changed. "+u.get(w.todo.ID).Key+": ", true)
		if got := u.get(w.todo.ID); got.SprintID == nil {
			u.Errorf("задача вышла из спринта вопреки отказу")
		}
	})
}

// plan_multiselect: галка, Shift-диапазон, x; панель с суммой SP, штриховка «+N» и
// предупреждение по пробному прогону; выбор на одной стороне; «Add to Sprint 4»
// одной транзакцией.
func TestBrowserPlanMultiselectDOSKA50(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, true, 12)
		u.login()
		u.open("/sprints/plan")
		box := func(taskID int64) string { return u.planRow(taskID) + " input.pick" }
		u.click(box(w.b1.ID))
		u.click(box(w.b2.ID))
		u.wait("панель выбора", `!document.querySelector("[data-plan-bar]").hidden && document.querySelector("[data-plan-count]").textContent === "2 selected · 8 SP"`)
		// Шесть в спринте + 8 выбранных = 14 против ёмкости 12 и velocity 5.
		u.wait("штриховка и предупреждение", `!document.querySelector(".cap-bar i.add").hidden && document.querySelector("[data-cap-warn]").textContent.includes("With the 2 selected: 14 / 12 SP, 2 over capacity and 9 over velocity")`)
		// Выбор на другой стороне снимает прежний.
		u.click(box(w.todo.ID))
		u.wait("одна сторона", `document.querySelectorAll("input.pick:checked").length === 1 && document.querySelector("[data-cap-add]").parentElement.hidden`)
		u.key("Escape")
		u.wait("Esc снял выбор", `document.querySelectorAll("input.pick:checked").length === 0 && document.querySelector("[data-plan-bar]").hidden`)
		// Shift-диапазон: первая и третья — три выбраны.
		u.click(box(w.b1.ID))
		u.shiftClick(box(w.b3.ID))
		u.wait("диапазон", `document.querySelector("[data-plan-count]").textContent === "3 selected · 8 SP"`)
		// x: на строке под курсором (j) отмечает и снимает.
		u.key("Escape")
		u.key("j")
		u.key("x")
		u.wait("x отметил", `document.querySelectorAll("input.pick:checked").length === 1`)
		u.key("x")
		u.wait("x снял", `document.querySelectorAll("input.pick:checked").length === 0`)
		// Пакет: все три в спринт.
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

// plan_picker: «▾» открывает выбор спринта по имени (Active и Planned, без
// закрытых), Enter добавляет в выбранный; Shift+A на строке делает то же с
// клавиатуры.
func TestBrowserPlanPickerDOSKA50(t *testing.T) {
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
		// Клавиатура: j (курсор на первую строку бэклога — b2), Shift+A, Enter — в Sprint 4.
		u.js(`document.activeElement.blur()`, nil) // j из keys.js не срабатывает на кнопке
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

// plan_undo: после действия в тосте role=status кнопка Undo и Ctrl+Z; возвращает
// тот же спринт и прежний статус; если задачу за это время тронули — 409 показан,
// ничего не откатано.
func TestBrowserPlanUndoDOSKA52(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		u.login()
		u.open("/sprints/plan")
		if r := u.jsStr(`document.getElementById("toast").getAttribute("role")`); r != "status" {
			u.Errorf("тост без role=status: %q", r)
		}
		// Снятие и Undo кнопкой: вернулась в тот же спринт, в To Do.
		u.click(u.planRow(w.todo.ID) + " button[data-plan-remove]")
		u.wait("Undo в тосте", `!!document.querySelector("#toast .toast-undo")`)
		u.click("#toast .toast-undo")
		u.waitToast("Undone", false)
		if got := u.get(w.todo.ID); got.SprintID == nil || *got.SprintID != w.cur.ID || got.Status != "ready" {
			u.Errorf("после Undo снятия: %v %s", got.SprintID, got.Status)
		}
		// Добавление и Ctrl+Z.
		u.wait("перерисовка", `!!document.querySelector(`+jsq(`.sp-panel[data-plan-side=backlog] `+u.planRow(w.b1.ID)+" button[data-plan-add]")+`)`)
		u.click(u.planRow(w.b1.ID) + " button[data-plan-add]")
		u.wait("Undo в тосте", `!!document.querySelector("#toast .toast-undo")`)
		u.js(`document.activeElement.blur()`, nil)
		u.key("Ctrl+Z")
		u.waitToast("Undone", false)
		if got := u.get(w.b1.ID); got.SprintID != nil || got.Status != "backlog" {
			u.Errorf("после Ctrl+Z: %v %s", got.SprintID, got.Status)
		}
		// Группа: два добавлены, оба откатываются.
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
		// 409: задачу тронули между действием и Undo.
		u.wait("перерисовка", `!!document.querySelector(`+jsq(u.planRow(w.b3.ID)+" button[data-plan-add]")+`)`)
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

// отмена группы — одним вызовом, всё или ничего. Тронули одну из двух
// задач — 409, не откатана ни одна, страница перечитана и показывает правду.
func TestBrowserPlanUndoGroupAtomicR5S7(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		u.login()
		u.open("/sprints/plan")
		u.click(u.planRow(w.b1.ID) + " input.pick")
		u.click(u.planRow(w.b2.ID) + " input.pick")
		u.click("[data-plan-bulk-add]")
		u.wait("Undo в тосте", `!!document.querySelector("#toast .toast-undo")`)
		u.patch(w.b2.ID, map[string]any{"title": "Changed meanwhile"}) // вторую тронули
		u.click("#toast .toast-undo")
		u.wait("отказ 409 показан", `document.getElementById("toast").classList.contains("bad")`)
		for _, tk := range []*service.TaskDTO{w.b1, w.b2} {
			if got := u.get(tk.ID); got.SprintID == nil || *got.SprintID != w.cur.ID {
				u.Errorf("%s: часть группы откатилась (%v), хотя пакет должен быть всё или ничего", tk.Title, got.SprintID)
			}
		}
		// Страница перечитана: обе строки в спринте, в бэклоге их нет.
		u.wait("перечитано", `!document.querySelector(`+jsq(planRowSel+`[data-id="`+id(w.b1.ID)+`"]`)+`) && !!document.querySelector(`+jsq(sprintRowSel+`[data-id="`+id(w.b2.ID)+`"]`)+`)`)
	})
}
