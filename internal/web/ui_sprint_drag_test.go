//go:build ui

package web

import (
	"context"
	"fmt"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// Перетаскивание двумя шагами: счётчик задач эпика приходит от сервера между dragstart и броском.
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
	u.wait("счётчик "+want, `(document.querySelector(".drag-count")||{}).textContent === `+jsq(want))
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
func chip(to any) string            { return fmt.Sprintf(`[data-drop-bar] [data-drop-to="%v"]`, to) }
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

func TestBrowserBacklogDragToSprint(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		u.login()
		u.open("/backlog")
		if !u.jsBool(`document.querySelector("[data-drop-bar]").hidden`) {
			u.Errorf("полоса видна без перетаскивания")
		}
		u.dragStart(mvRow(w.b1))
		if u.jsStr(`getComputedStyle(document.querySelector("[data-drop-bar]")).position`) != "fixed" {
			u.Errorf("полоса не поверх страницы")
		}
		if r := u.dragDrop(chip(w.cur.ID), 0.5); !r.Accepted || !r.Marked {
			u.Errorf("одна в спринт: %+v", r)
		}
		u.waitToast("→ Sprint 4 (Backlog → To Do)", false)
		u.inSprint(w.b1, w.cur.ID)
		u.mvUndo(w.b1, 0)
		if got := u.get(w.b1.ID); got.Status != "backlog" {
			u.Errorf("статус после Undo: %s", got.Status)
		}

		u.wait("строка", `!!document.querySelector(`+jsq(mvRow(w.b3))+`)`)
		tick(u, w.b1, w.b2, w.b3)
		u.dragStart(mvRow(w.b2))
		u.mvCount("3 issues")
		u.dragDrop(chip(w.next.ID), 0.5)
		u.waitToast("3 tasks added to Sprint 5", false)
		for _, tk := range []*service.TaskDTO{w.b1, w.b2, w.b3} {
			u.inSprint(tk, w.next.ID)
		}
		u.mvUndo(w.b3, 0)

		u.wait("строка", `!!document.querySelector(`+jsq(mvRow(w.b1))+`)`)
		u.mvDrag(mvRow(w.b1), chip("next"))
		u.waitToast("→ Sprint 5", false) // запланированный есть — он и есть следующий
		u.inSprint(w.b1, w.next.ID)

		// порядок по-прежнему меняется броском на строку
		u.wait("строка", `!!document.querySelector("ol.ranked `+`li[data-id='`+id(w.b3.ID)+`']")`)
		u.dragStart(mvRow(w.b3))
		if r := u.dragDrop(mvRow(w.b2), 0.1); !r.Accepted || !r.Marked {
			u.Errorf("порядок: %+v", r)
		}
		u.wait("порядок", `(() => { const ids = [...document.querySelectorAll("ol.ranked li.row")].map((x) => x.dataset.id); return ids.indexOf("`+id(w.b3.ID)+`") < ids.indexOf("`+id(w.b2.ID)+`"); })()`)
		u.inSprint(w.b3, 0)

		for _, g := range []string{"assignee", "epic"} {
			u.open("/backlog?group=" + g)
			u.mvDrag(mvRow(w.b3), chip(w.cur.ID))
			u.waitToast("→ Sprint 4", false)
			u.inSprint(w.b3, w.cur.ID)
			u.mvUndo(w.b3, 0)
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
		u.mvDrag(mvRow(w.b1), next+" h2") // пустой спринт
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
		u.mvCount("2 issues")
		u.dragDrop(chip("next"), 0.5)
		u.waitToast("2 tasks added to Sprint 5", false)
		u.inSprint(w.b2, w.next.ID)
		u.mvUndo(w.b2, 0)

		// сделанную из идущего не вынуть: не тащится, а в пакете отказ всего пакета
		u.wait("перерисовка", `!!document.querySelector(`+jsq(mvRow(w.done))+`)`)
		if u.jsBool(`document.querySelector(` + jsq(mvRow(w.done)) + `).draggable`) {
			u.Errorf("сделанная перетаскивается")
		}
		tick(u, w.todo, w.done)
		u.mvDrag(mvRow(w.todo), backlog+" h2")
		u.wait("отказ", `document.getElementById("toast").classList.contains("bad")`)
		u.waitToast("Nothing changed", true)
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
			if n := u.jsInt(`document.querySelectorAll("#main [draggable=true], #main input.pick, #main .handle:not(.none), #main .grip, #main [data-drop-bar]").length`); n != 0 {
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
		u.open("/backlog")
		u.dragStart(mvRow(epic))
		u.mvCount("2 issues")
		u.dragDrop(chip(w.cur.ID), 0.5)
		u.waitToast("2 tasks added to Sprint 4", false)
		u.inSprint(c1, w.cur.ID)
		u.inSprint(c2, w.cur.ID)
		u.inSprint(placed, w.next.ID)
		u.inSprint(epic, 0)
		u.mvUndo(c1, 0)
		u.inSprint(c2, 0)

		u.wait("строка", `!!document.querySelector(`+jsq(mvRow(empty))+`)`)
		u.dragStart(mvRow(empty))
		u.mvCount("Nothing to move")
		if r := u.dragDrop(chip(w.cur.ID), 0.5); r.Marked {
			u.Errorf("пустой эпик подсвечивает цель")
		}
		u.waitToast("Nothing to move", false)
		u.inSprint(empty, 0)

		tick(u, epic)
		u.click("[data-bulk] [data-sprint-pick=bulk]")
		u.wait("выбор", `!!document.querySelector(".combo [data-value='Sprint 4']")`)
		u.click(".combo [data-value='Sprint 4']")
		u.wait("добавлены", `(() => { const b = document.querySelector("dialog[open] [data-ask-ok]"); if (b) b.click(); return /Added to Sprint 4: 2/.test(document.getElementById("toast").textContent); })()`)
		u.inSprint(c1, w.cur.ID)
		u.inSprint(c2, w.cur.ID)
		u.inSprint(epic, 0)
		u.api("POST", "/api/v1/issues/bulk", map[string]any{"ids": []int64{c1.ID, c2.ID}, "sprint": "backlog"}, nil)

		// заголовок группы: только показанное фильтром, и свёрнутая тоже
		for _, c := range []struct {
			path string
			n    int
		}{{"/backlog?group=epic", 2}, {"/backlog?group=epic&q=Child+two", 1}} {
			u.open(c.path)
			head := `[data-group="e` + id(epic.ID) + `"] .grp-h`
			u.click(head + " [data-group-toggle]")
			u.wait("свёрнута", `!!document.querySelector('[data-group="e`+id(epic.ID)+`"].collapsed')`)
			u.dragStart(head)
			if c.n > 1 {
				u.mvCount("2 issues")
			}
			u.dragDrop(chip(w.cur.ID), 0.5)
			u.waitToast("Sprint 4", false)
			u.inSprint(c2, w.cur.ID)
			if c.n > 1 {
				u.inSprint(c1, w.cur.ID)
			} else {
				u.inSprint(c1, 0)
			}
			u.inSprint(epic, 0)
			u.mvUndo(c2, 0)
			u.click(head + " [data-group-toggle]")
		}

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

func TestBrowserSprintsDragToNextWithoutPlanned(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		cur := u.sprint("alpha", "Sprint 4", nil)
		u.startSprint(cur.ID)
		a := u.task("alpha", "In work", map[string]any{"sprint": cur.ID})
		b := u.task("alpha", "Waiting", nil)
		u.login()
		u.open("/sprints")
		u.mvDrag(mvRow(b), chip("next"))
		u.waitToast("→ Next sprint", false)
		u.wait("отметка", `!!document.querySelector(`+jsq(`[data-next-group] `+mvRow(b))+`)`)
		u.mvDrag(mvRow(a), `[data-next-group] h2`)
		u.waitToast("→ Next sprint", false)
		if !u.get(a.ID).NextSprint {
			u.Errorf("из идущего в следующий: отметки нет")
		}
		u.mvUndo(a, cur.ID)
		u.wait("перерисовка", `!!document.querySelector(`+jsq(`[data-next-group] `+mvRow(b))+`)`)
		u.mvDrag(mvRow(b), ".sprint-backlog[data-drop-to=backlog] ul")
		u.waitToast("mark is cleared", false)
		if u.get(b.ID).NextSprint {
			u.Errorf("отметка не снята")
		}
	})
}
