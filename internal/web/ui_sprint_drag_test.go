//go:build ui

package web

import (
	"context"
	"fmt"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// Drag in two steps: the epic's issue counter arrives from the server between dragstart and drop.
const dragStartJS = `((sel) => {
  const s = document.querySelector(sel);
  if (!s) return "нет " + sel;
  if (s.getAttribute("draggable") !== "true") return "не перетаскивается";
  const tops = () => JSON.stringify([...document.querySelectorAll("li[data-at], article, .sprint-backlog, .grp-h")].map((x) => x.getBoundingClientRect().top + ":" + x.offsetHeight));
  const before = tops();
  window.__drag = {s, dt: new DataTransfer()};
  s.dispatchEvent(new DragEvent("dragstart", {bubbles: true, cancelable: true, dataTransfer: window.__drag.dt, clientX: 100, clientY: 100}));
  return tops() === before ? "" : "страница сдвинулась";
})(%s)`

const dragDropJS = `((sel, frac) => {
  const d = document.querySelector(sel), g = window.__drag;
  if (!d) return {err: "нет " + sel};
  const r = d.getBoundingClientRect();
  const fire = (el, type) => el.dispatchEvent(new DragEvent(type, {bubbles: true, cancelable: true, dataTransfer: g.dt, clientX: r.left + r.width / 2, clientY: r.top + r.height * frac}));
  const accepted = !fire(d, "dragover");
  const marked = !!d.closest(".over-drop, .drop-before, .drop-after");
  if (accepted) fire(d, "drop");
  fire(g.s, "dragend");
  return {accepted, marked};
})(%s, %v)`

type dropRes struct {
	Err              string
	Accepted, Marked bool
}

func (u *U) dragStart(src string) {
	if msg := u.jsStr(fmt.Sprintf(dragStartJS, jsq(src))); msg != "" {
		u.Fatalf("перетаскивание %s: %s", src, msg)
	}
}

func (u *U) dragDrop(dst string, frac float64) dropRes {
	var r dropRes
	u.js(fmt.Sprintf(dragDropJS, jsq(dst), frac), &r)
	if r.Err != "" {
		u.Fatalf("бросок: %s", r.Err)
	}
	return r
}

func (u *U) mvDrag(src, dst string) dropRes {
	u.dragStart(src)
	return u.dragDrop(dst, 0.5)
}

func (u *U) mvCount(want string) {
	u.wait("счётчик "+want, `((document.querySelector(".drag-chip")||{}).textContent||"").includes(`+jsq(want)+`)`)
}

func (u *U) inSprint(t *service.TaskDTO, sprint int64) {
	got := u.get(t.ID)
	var have int64
	if got.SprintID != nil {
		have = *got.SprintID
	}
	if have != sprint {
		u.Errorf("%s: спринт %d, ждали %d", t.Title, have, sprint)
	}
}

func mvRow(t *service.TaskDTO) string { return `li[data-at][data-id="` + id(t.ID) + `"]` }
func tick(u *U, ts ...*service.TaskDTO) {
	for _, t := range ts {
		u.click(mvRow(t) + " input.pick")
	}
}
func (u *U) mvUndo(t *service.TaskDTO, at int64) {
	u.wait("Undo в тосте", `!!document.querySelector("#toast .toast-undo")`)
	u.click("#toast .toast-undo")
	u.waitToast("Undone", false)
	u.inSprint(t, at)
}

// Chooses a sprint with the bottom panel button; the confirmation may accept itself.
func (u *U) toSprint(value, toast string) {
	u.click("[data-bulk] [data-sprint-pick=bulk]")
	u.wait("выбор", `!!document.querySelector(".combo [data-value='`+value+`']")`)
	u.click(".combo [data-value='" + value + "']")
	u.wait(toast, `(() => { const b = document.querySelector("dialog[open] [data-ask-ok]"); if (b) b.click(); return document.getElementById("toast").textContent.includes(`+jsq(toast)+`); })()`)
}

func TestBrowserBacklogDrag(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		u.api("POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{w.next.ID}, "sprint": "backlog"}, nil)
		u.login()
		u.open("/backlog")

		// Order changes by a drop on a row.
		u.dragStart(mvRow(w.b3))
		if r := u.dragDrop(mvRow(w.b2), 0.1); !r.Accepted || !r.Marked {
			u.Errorf("порядок: %+v", r)
		}
		u.wait("порядок", `(() => { const ids = [...document.querySelectorAll("ol.ranked li.row")].map((x) => x.dataset.id); return ids.indexOf("`+id(w.b3.ID)+`") < ids.indexOf("`+id(w.b2.ID)+`"); })()`)
		u.inSprint(w.b3, 0)

		// Into the sprint with checkboxes and the bottom panel button.
		u.wait("строка", `!!document.querySelector(`+jsq(mvRow(w.b1))+`)`)
		tick(u, w.b1, w.b2)
		if u.jsStr(`getComputedStyle(document.querySelector("[data-bulk]")).position`) != "fixed" {
			u.Errorf("панель действий двигает список")
		}
		u.toSprint("Sprint 4", "Sprint 4")
		u.inSprint(w.b1, w.cur.ID)
		u.inSprint(w.b2, w.cur.ID)
		if u.jsInt(`document.querySelectorAll("a[draggable=false]").length`) == 0 {
			u.Errorf("ссылки строк таскаются вместо строк")
		}
	})
}

func TestBrowserBacklogDragNextSection(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		a := u.task("alpha", "Marked", map[string]any{"sprint": "next"})
		b := u.task("alpha", "Plain", nil)
		c := u.task("alpha", "Other", nil)
		u.login()
		for _, path := range []string{"/backlog", "/backlog?group=assignee"} {
			u.open(path)
			u.dragStart(mvRow(b))
			u.mvCount("Plain")
			u.dragDrop("[data-next-group] h2", 0.5)
			u.waitToast("→ Next sprint", false)
			u.wait("отметка", `!!document.querySelector(`+jsq(`[data-next-group] `+mvRow(b))+`)`)
			u.mvDrag(mvRow(b), mvRow(c))
			u.waitToast("mark is cleared", false)
			u.wait("обратно", `!document.querySelector(`+jsq(`[data-next-group] `+mvRow(b))+`)`)
		}
		if !u.get(a.ID).NextSprint || u.get(b.ID).NextSprint {
			u.Errorf("отметки не те")
		}
	})
}

func TestBrowserSprintsDrag(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		u.login()
		u.open("/sprints")
		backlog, next := `.sprint-backlog[data-drop-to=backlog]`, fmt.Sprintf(`article[data-sprint="%d"]`, w.next.ID)
		cur := fmt.Sprintf(`article[data-sprint="%d"]`, w.cur.ID)
		u.dragStart(mvRow(w.b1))
		if r := u.dragDrop(backlog+" h2", 0.5); r.Accepted || r.Marked {
			u.Errorf("свой же список принимает бросок: %+v", r)
		}
		u.mvDrag(mvRow(w.b1), next+" h2") // empty sprint
		u.waitToast("→ Sprint 5", false)
		u.inSprint(w.b1, w.next.ID)
		u.wait("перерисовка", `!!document.querySelector(`+jsq(next+" "+mvRow(w.b1))+`)`)
		u.mvDrag(mvRow(w.b1), cur+" h2")
		u.waitToast("→ Sprint 4", false)
		u.mvUndo(w.b1, w.next.ID)

		u.wait("перерисовка", `!!document.querySelector(`+jsq(next+" "+mvRow(w.b1))+`)`)
		u.mvDrag(mvRow(w.b1), backlog+" h2")
		u.waitToast("left Sprint 5 and is back in Backlog", false)
		u.inSprint(w.b1, 0)
		u.mvUndo(w.b1, w.next.ID)

		u.wait("перерисовка", `!!document.querySelector(`+jsq(mvRow(w.b2))+`)`)
		tick(u, w.b2, w.b3)
		u.dragStart(mvRow(w.b3))
		u.wait("счётчик", `(document.querySelector(".drag-chip .n") || {}).textContent === "2"`)
		u.dragDrop(cur+" h2", 0.5)
		u.waitToast("2 tasks added to Sprint 4", false)
		u.mvUndo(w.b2, 0)

		// A started issue goes to the backlog through To Do, and this is said.
		u.wait("перерисовка", `!!document.querySelector(`+jsq(mvRow(w.wip))+`)`)
		u.mvDrag(mvRow(w.wip), backlog+" h2")
		u.waitToast("Started work went back through To Do", false)
		u.inSprint(w.wip, 0)
		u.mvUndo(w.wip, w.cur.ID)
		if got := u.get(w.wip.ID); got.Status != "in_progress" {
			u.Errorf("после Undo статус: %s", got.Status)
		}

		// A done issue of the running sprint cannot be taken out: it does not drag, and a batch is refused whole.
		u.wait("перерисовка", `!!document.querySelector(`+jsq(mvRow(w.done))+`)`)
		tick(u, w.todo, w.done)
		u.wait("причина над панелью", `/Nothing changed. .*finished work stays/.test((document.querySelector(".bar-why") || {}).textContent) && document.querySelector("[data-bulk-sprint-remove]").getAttribute("aria-disabled") === "true"`)
		u.dragStart(mvRow(w.todo))
		u.wait("отказ словами", `(() => { const h = document.querySelector(`+jsq(backlog+" h2")+`), e = new DragEvent("dragover", {bubbles: true, cancelable: true, dataTransfer: window.__drag.dt}); return h.dispatchEvent(e) && /finished work stays/.test((document.querySelector(".drop-say.no") || {}).textContent); })()`)
		u.js(`window.__drag.s.dispatchEvent(new DragEvent("dragend", {bubbles: true}))`, nil)
		u.inSprint(w.todo, w.cur.ID)
		u.inSprint(w.done, w.cur.ID)
	})
}

func TestBrowserSprintDragNeedsPlanRight(t *testing.T) {
	uiTest(t, func(u *U) {
		planSetup(u, false, 12)
		u.st.SetMember(context.Background(), "alpha", u.person("vera").ID, store.RoleViewer)
		u.loginUser("vera", "vera-password-1")
		for _, path := range []string{"/backlog", "/sprints", "/sprints/plan", "/backlog?group=epic"} {
			u.open(path)
			if n := u.jsInt(`document.querySelectorAll("#main [draggable=true], #main input.pick, #main .grip:not(.off)").length`); n != 0 {
				u.Errorf("%s: у читателя %d ручек и галочек", path, n)
			}
		}
	})
}

func TestBrowserEpicDragToSprint(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		epic := u.task("alpha", "Big one", map[string]any{"type": "epic"})
		empty := u.task("alpha", "Hollow one", map[string]any{"type": "epic"})
		c1 := u.task("alpha", "Child one", map[string]any{"parent": epic.ID})
		c2 := u.task("alpha", "Child two", map[string]any{"parent": epic.ID})
		placed := u.task("alpha", "Child placed", map[string]any{"parent": epic.ID, "sprint": w.next.ID})
		u.login()
		u.open("/sprints")
		u.dragStart(mvRow(epic))
		u.wait("счётчик", `(document.querySelector(".drag-chip .n") || {}).textContent === "2"`)
		u.dragDrop(fmt.Sprintf(`article[data-sprint="%d"] h2`, w.cur.ID), 0.5)
		u.waitToast("2 tasks added to Sprint 4", false)
		u.inSprint(c1, w.cur.ID)
		u.inSprint(c2, w.cur.ID)
		u.inSprint(placed, w.next.ID)
		u.inSprint(epic, 0)
		u.mvUndo(c1, 0)
		u.inSprint(c2, 0)

		u.wait("строка", `!!document.querySelector(`+jsq(mvRow(empty))+`)`)
		u.dragStart(mvRow(empty))
		u.wait("нечего", `/Nothing to move/.test((document.querySelector(".drag-chip") || {}).textContent)`)
		if r := u.dragDrop(fmt.Sprintf(`article[data-sprint="%d"] h2`, w.cur.ID), 0.5); r.Marked {
			u.Errorf("пустой эпик подсвечивает цель")
		}
		u.waitToast("Nothing to move", false)
		u.inSprint(empty, 0)

		u.open("/backlog")
		tick(u, epic)
		u.toSprint("Sprint 4", "Added to Sprint 4: 2")
		u.inSprint(c1, w.cur.ID)
		u.inSprint(c2, w.cur.ID)
		u.inSprint(epic, 0)
		u.api("POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{c1.ID, c2.ID}, "sprint": "backlog"}, nil)

		for _, path := range []string{"/sprints?group=epic", "/sprints/plan?group=epic&sprint=" + id(w.cur.ID)} {
			u.open(path)
			dst := fmt.Sprintf(`article[data-sprint="%d"] h2`, w.cur.ID)
			key := "s0:e"
			if path[:13] == "/sprints/plan" {
				dst, key = ".sp-panel[data-plan-side=sprint] .sp-rule", "b:e"
			}
			u.mvDrag(`[data-group="`+key+id(epic.ID)+`"] .grp-h[draggable=true]`, dst)
			u.waitToast("2 tasks added to Sprint 4", false)
			u.inSprint(c1, w.cur.ID)
			u.inSprint(placed, w.next.ID)
			u.mvUndo(c1, 0)
		}
	})
}

func TestBrowserSprintsDragNextWithoutPlanned(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		cur := u.sprint("alpha", "Sprint 4", nil)
		u.startSprint(cur.ID)
		a := u.task("alpha", "In work", map[string]any{"sprint": cur.ID})
		u.task("alpha", "Marked", map[string]any{"sprint": "next"})
		b := u.task("alpha", "Waiting", nil)
		u.login()
		u.open("/sprints")
		u.mvDrag(mvRow(b), `[data-next-group] h2`)
		u.waitToast("→ Next sprint", false)
		u.wait("отметка", `!!document.querySelector(`+jsq(`[data-next-group] `+mvRow(b))+`)`)
		u.mvDrag(mvRow(a), `[data-next-group] h2`)
		u.waitToast("→ Next sprint", false)
		if !u.get(a.ID).NextSprint {
			u.Errorf("из идущего в следующий: отметки нет")
		}
		u.mvUndo(a, cur.ID)
	})
}

func TestBrowserPlanStrip(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		epic := u.task("alpha", "Epic", map[string]any{"type": "epic"})
		child := u.task("alpha", "Child", map[string]any{"parent": epic.ID, "estimate": 2})
		later6 := u.sprint("alpha", "Sprint 6", nil)
		u.login()
		u.open("/sprints/plan")
		toggle := "[data-strip-toggle]"
		state := func() string {
			return u.jsStr(`document.querySelector("[data-strip-toggle]").getAttribute("aria-pressed") + " " + document.querySelectorAll(".drop-strip").length`)
		}
		if got := state(); got != "false 0" {
			u.Errorf("по умолчанию: %s", got)
		}
		u.click(toggle)
		u.wait("полоса", `!!document.querySelector(".drop-strip[hidden]")`)
		u.open("/sprints/plan")
		if got := state(); got != "true 1" {
			u.Errorf("после перезагрузки: %s", got)
		}
		cell := func(to string) string { return `.drop-cell[data-drop-to="` + to + `"]` }
		later := cell(id(later6.ID))

		u.dragStart(mvRow(w.b1))
		u.wait("станет", `/will be \d+/.test(document.querySelector(`+jsq(later+" span")+`).textContent) && !document.querySelector(".drop-strip").hidden`)
		if r := u.dragDrop(later, 0.5); !r.Accepted {
			u.Errorf("спринт с полосы не принял")
		}
		u.waitToast("Sprint 6", false)
		u.inSprint(w.b1, later6.ID)

		u.wait("перерисовка", `!!document.querySelector(`+jsq(mvRow(w.b2))+`)`)
		tick(u, w.b2, w.b3)
		u.mvDrag(mvRow(w.b2), later)
		u.waitToast("2 tasks added to Sprint 6", false)
		u.inSprint(w.b3, later6.ID)

		u.wait("перерисовка", `!!document.querySelector(`+jsq(mvRow(epic))+`)`)
		u.mvDrag(mvRow(epic), later)
		u.waitToast("Sprint 6", false)
		u.inSprint(child, later6.ID)
		u.inSprint(epic, 0)

		// Refused: a done issue does not leave the running sprint.
		u.wait("перерисовка", `!!document.querySelector(`+jsq(mvRow(w.done))+`)`)
		u.dragStart(mvRow(w.done))
		u.wait("отказ в ячейке", `/finished work stays/.test(document.querySelector(`+jsq(later+" span")+`).textContent) && document.querySelector(`+jsq(later)+`).classList.contains("no")`)
		if r := u.dragDrop(later, 0.5); r.Accepted {
			u.Errorf("отказ принят")
		}
		u.inSprint(w.done, w.cur.ID)

		u.click(toggle)
		u.wait("выключена", `!document.querySelector(".drop-strip")`)
		if got := state(); got != "false 0" {
			u.Errorf("после выключения: %s", got)
		}
	})
}

func TestBrowserBoardToBacklog(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		u.login()
		u.open("/")
		u.wait("доска", `!!document.querySelector(".card[data-id]")`)
		card := func(tk *service.TaskDTO) string { return `.card[data-id="` + id(tk.ID) + `"]` }
		panel := "[data-backlog-panel] h2"

		u.dragStart(card(w.wip))
		u.wait("по дороге", `(() => { const h = document.querySelector(`+jsq(panel)+`), e = new DragEvent("dragover", {bubbles: true, cancelable: true, dataTransfer: window.__drag.dt}); return !h.dispatchEvent(e) && /returns to To Do/.test((document.querySelector(".drop-say") || {}).textContent); })()`)
		u.dragDrop(panel, 0.5)
		u.waitToast("Started work went back through To Do", false)
		u.inSprint(w.wip, 0)
		u.mvUndo(w.wip, w.cur.ID)
		if got := u.get(w.wip.ID); got.Status != "in_progress" {
			u.Errorf("после Undo статус: %s", got.Status)
		}

		// Marked together; a done one lets nobody leave.
		u.open("/")
		u.wait("перерисовка", `!!document.querySelector(`+jsq(card(w.done))+`)`)
		tick := func(list ...*service.TaskDTO) {
			for _, tk := range list {
				u.js(`document.querySelector(`+jsq(card(tk)+" input.pick")+`).click()`, nil)
			}
		}
		tick(w.todo, w.done)
		u.wait("причина", `/Nothing changed. .*finished work stays/.test((document.querySelector(".bar-why") || {}).textContent) && document.querySelector("[data-board-bar] [data-bulk-sprint-remove]").getAttribute("aria-disabled") === "true"`)
		u.dragStart(card(w.todo))
		u.mvCount("2")
		u.wait("отказ в панели", `(() => { const h = document.querySelector(`+jsq(panel)+`), e = new DragEvent("dragover", {bubbles: true, cancelable: true, dataTransfer: window.__drag.dt}); return h.dispatchEvent(e) && /finished work stays/.test((document.querySelector(".drop-say.no") || {}).textContent); })()`)
		u.js(`window.__drag.s.dispatchEvent(new DragEvent("dragend", {bubbles: true}))`, nil)
		u.inSprint(w.todo, w.cur.ID)

		tick(w.done, w.wip)
		u.wait("можно", `!document.querySelector(".bar-why")`)
		u.click("[data-board-bar] [data-bulk-sprint-remove]")
		u.waitToast("Started work went back", false)
		u.inSprint(w.todo, 0)
		u.inSprint(w.wip, 0)
		u.wait("панель скрыта", `document.querySelector("[data-board-bar]").hidden`)
	})
}

func TestBrowserBoardToOtherSprint(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		u.login()
		u.open("/")
		u.wait("доска", `!!document.querySelector(".card[data-id]")`)
		for _, tk := range []*service.TaskDTO{w.todo, w.wip} {
			u.js(`document.querySelector('.card[data-id="`+id(tk.ID)+`"] input.pick').click()`, nil)
		}
		u.click("[data-board-bar] [data-sprint-pick=bulk]")
		u.wait("выбор", `!!document.querySelector(".combo [data-value=next]") && !!document.querySelector(".combo [data-value='Sprint 5']")`)
		u.click(".combo [data-value='Sprint 5']")
		u.wait("перенесены", `(() => { const b = document.querySelector("dialog[open] [data-ask-ok]"); if (b) b.click(); return document.getElementById("toast").textContent.includes("Added to Sprint 5: 2"); })()`)
		u.inSprint(w.todo, w.next.ID)
		u.inSprint(w.wip, w.next.ID)
		if got := u.get(w.wip.ID); got.Status != "in_progress" {
			u.Errorf("начатая сменила статус: %s", got.Status)
		}
	})
}
