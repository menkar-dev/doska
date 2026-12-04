//go:build ui

package main

// DOSKA-51: перетаскивание между панелями экрана планирования.

import (
	"fmt"
	"sort"
	"testing"
)

// dnd — HTML5 DnD событиями с общим DataTransfer (как dragJS доски): тянет src, роняет на dst.
// Возвращает, принял ли dst бросок (dragover отменён) и была ли зона «Drop here» видна во время.
const planDragJS = `((src, dst, frac) => {
  const s = document.querySelector(src), d = document.querySelector(dst);
  if (!s) return {err: "нет " + src};
  if (!d) return {err: "нет " + dst};
  if (s.getAttribute("draggable") !== "true") return {err: "не перетаскивается"};
  const dt = new DataTransfer();
  const r = d.getBoundingClientRect();
  const fire = (el, type) => el.dispatchEvent(new DragEvent(type, {bubbles: true, cancelable: true, dataTransfer: dt, clientX: r.left + r.width / 2, clientY: r.top + r.height * frac}));
  fire(s, "dragstart");
  const zone = document.querySelector("[data-plan-drop]");
  const zoneShown = !!zone && !zone.hidden;
  fire(d, "dragenter");
  const accepted = !fire(d, "dragover");
  if (accepted) fire(d, "drop");
  fire(s, "dragend");
  return {accepted, zoneShown};
})(%s, %s, %s)`

type planDragRes struct {
	Err                 string
	Accepted, ZoneShown bool
}

func (u *U) planDrag(src, dst string, frac float64) planDragRes {
	var r planDragRes
	u.js(fmt.Sprintf(planDragJS, jsq(src), jsq(dst), fmt.Sprintf("%v", frac)), &r)
	if r.Err != "" {
		u.Fatalf("перетаскивание: %s", r.Err)
	}
	return r
}

// DOSKA-51 plan_drag_to_sprint / plan_drag_back / plan_drag_rank / группа.
func TestBrowserPlanDragDropDOSKA51(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		u.login()
		u.open("/sprints/plan")
		back, spr := `.sp-panel[data-plan-side=backlog] `, `.sp-panel[data-plan-side=sprint] `
		// Зона «Drop here…» скрыта, пока не тянут.
		if !u.jsBool(`document.querySelector("[data-plan-drop]").hidden`) {
			u.Errorf("зона видна без перетаскивания")
		}
		// Бэклог → спринт: To Do, зона была видна.
		r := u.planDrag(back+u.planRow(w.b1.ID), spr+".sp-rule", 0.5)
		if !r.Accepted || !r.ZoneShown {
			u.Errorf("бросок в спринт: %+v", r)
		}
		u.waitToast("→ Sprint 4 (Backlog → To Do)", false)
		if got := u.get(w.b1.ID); got.SprintID == nil || got.Status != "ready" {
			u.Errorf("b1: %v %s", got.SprintID, got.Status)
		}
		// Спринт → бэклог: To Do → Backlog.
		u.wait("b1 в правой панели", `!!document.querySelector(`+jsq(spr+u.planRow(w.b1.ID))+`)`)
		r = u.planDrag(spr+u.planRow(w.todo.ID), back+".sp-list", 0.5)
		if !r.Accepted {
			u.Errorf("бросок в бэклог не принят")
		}
		u.waitToast("left Sprint 4 and is back in Backlog", false)
		if got := u.get(w.todo.ID); got.SprintID != nil || got.Status != "backlog" {
			u.Errorf("todo: %v %s", got.SprintID, got.Status)
		}
		// Начатая не перетаскивается.
		if u.jsBool(`document.querySelector(` + jsq(spr+u.planRow(w.wip.ID)) + `).getAttribute("draggable") === "true"`) {
			u.Errorf("начатая задача перетаскивается")
		}
		// Внутри бэклога: b3 перед b2 — ранг меняется.
		u.wait("b3 в бэклоге", `!!document.querySelector(`+jsq(back+u.planRow(w.b3.ID))+`)`)
		r = u.planDrag(back+u.planRow(w.b3.ID), back+u.planRow(w.b2.ID), 0.1)
		if !r.Accepted {
			u.Errorf("ранг: бросок не принят")
		}
		u.waitToast("Re-ranked", false)
		var list struct{ Tasks []Task }
		u.api("GET", "/api/tasks?backlog=1", nil, &list)
		sort.SliceStable(list.Tasks, func(i, j int) bool { return list.Tasks[i].Rank < list.Tasks[j].Rank })
		var order []int64
		for _, tk := range list.Tasks {
			order = append(order, tk.ID)
		}
		pos := map[int64]int{}
		for i, x := range order {
			pos[x] = i
		}
		if pos[w.b3.ID] >= pos[w.b2.ID] {
			u.Errorf("b3 должна стоять перед b2: %v", order)
		}
		// Бросок на сам бэклог из бэклога (не на строку) не принимается.
		r = u.planDrag(back+u.planRow(w.b2.ID), back+"h2", 0.5)
		if r.Accepted {
			u.Errorf("бросок бэклога на заголовок бэклога принят")
		}
	})
}

// DOSKA-51 plan_drag_group: отмеченные строки тянутся вместе, одним пакетом.
func TestBrowserPlanDragGroupDOSKA51(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 12)
		u.login()
		u.open("/sprints/plan")
		u.click(u.planRow(w.b1.ID) + " input.pick")
		u.click(u.planRow(w.b2.ID) + " input.pick")
		r := u.planDrag(`.sp-panel[data-plan-side=backlog] `+u.planRow(w.b2.ID), `.sp-panel[data-plan-side=sprint] .sp-rule`, 0.5)
		if !r.Accepted {
			u.Errorf("группа не принята")
		}
		u.waitToast("2 tasks added to Sprint 4", false)
		for _, tk := range []*Task{w.b1, w.b2} {
			if got := u.get(tk.ID); got.SprintID == nil || got.Status != "ready" {
				u.Errorf("%s: %v %s", tk.Title, got.SprintID, got.Status)
			}
		}
		if got := u.get(w.b3.ID); got.SprintID != nil {
			u.Errorf("неотмеченная b3 уехала вместе с группой")
		}
	})
}
