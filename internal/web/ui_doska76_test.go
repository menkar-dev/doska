//go:build ui

package web

import (
	"fmt"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
)

// planContrastJS — AA по тексту экрана: 4.5, для крупного (от 24 px или от 18.66 px жирным) 3;
// отключённое и скрытое из проверки выпадает, как в WCAG.
const planContrastJS = `(() => {
  const parse = (s) => { const m = s.match(/rgba?\(([^)]+)\)/); if (!m) return null; const p = m[1].split(/[ ,\/]+/).filter(Boolean).map(Number); return { r: p[0], g: p[1], b: p[2], a: p.length > 3 ? p[3] : 1 }; };
  const over = (f, b) => ({ r: f.r * f.a + b.r * (1 - f.a), g: f.g * f.a + b.g * (1 - f.a), b: f.b * f.a + b.b * (1 - f.a), a: 1 });
  const lum = (c) => { const f = (v) => { v /= 255; return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4); }; return 0.2126 * f(c.r) + 0.7152 * f(c.g) + 0.0722 * f(c.b); };
  const bgOf = (el) => {
    const stack = [];
    for (let e = el; e; e = e.parentElement) { const c = parse(getComputedStyle(e).backgroundColor); if (c && c.a > 0) { stack.push(c); if (c.a === 1) break; } }
    let base = { r: 255, g: 255, b: 255, a: 1 };
    for (const c of stack.reverse()) base = over(c, base);
    return base;
  };
  const bad = []; let seen = 0;
  const w = document.createTreeWalker(document.querySelector("[data-plan]"), NodeFilter.SHOW_TEXT);
  for (let n; (n = w.nextNode());) {
    if (!n.nodeValue.trim()) continue;
    const el = n.parentElement;
    if (!el.getClientRects().length || el.closest("[hidden], :disabled")) continue;
    const cs = getComputedStyle(el);
    if (cs.visibility === "hidden" || Number(cs.opacity) === 0) continue;
    seen++;
    const bg = bgOf(el), fg0 = parse(cs.color);
    if (!fg0) continue;
    const fg = over(fg0, bg);
    const l1 = lum(fg), l2 = lum(bg);
    const ratio = (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
    const px = parseFloat(cs.fontSize), bold = Number(cs.fontWeight) >= 700;
    const need = px >= 24 || (px >= 18.66 && bold) ? 3 : 4.5;
    if (ratio < need) bad.push(n.nodeValue.trim().slice(0, 30) + " " + ratio.toFixed(2) + "<" + need);
  }
  if (seen < 20) bad.push("проверено только " + seen + " текстов");
  return bad.join(" | ");
})()`

// plan_contrast_aa: текст экрана планирования проходит AA (светлая тема harness).
func TestBrowserPlanContrastAADOSKA76(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, true, 12)
		u.login()
		u.open("/sprints/plan")
		u.wait("экран", `!!document.querySelector("[data-plan]")`)
		u.click(u.planRow(w.b1.ID) + " input.pick")
		u.wait("панель выбора", `!document.querySelector("[data-plan-bar]").hidden`)
		if bad := u.jsStr(planContrastJS); bad != "" {
			u.Errorf("контраст ниже AA: %s", bad)
		}
	})
}

// plan_bulk_all_or_nothing: пакет с задачей, тронутой после загрузки страницы, отклоняется
// целиком — ни одна из выбранных не уходит в спринт, причина по задаче в тосте.
func TestBrowserPlanBulkAllOrNothingDOSKA76(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, true, 12)
		u.login()
		u.open("/sprints/plan")
		box := func(taskID int64) string { return u.planRow(taskID) + " input.pick" }
		u.click(box(w.b1.ID))
		u.click(box(w.b2.ID))
		u.wait("панель выбора", `document.querySelector("[data-plan-count]").textContent.startsWith("2 selected")`)
		u.patch(w.b2.ID, map[string]any{"priority": 0})
		u.click("[data-plan-bulk-add]")
		u.waitToast("Nothing changed. ", true)
		for _, tk := range []*service.TaskDTO{w.b1, w.b2} {
			if got := u.get(tk.ID); got.SprintID != nil {
				u.Errorf("%s ушла в спринт при отказе пакета", tk.Title)
			}
		}
		if n := u.count(planRowSel); n != 3 {
			u.Errorf("строк бэклога %d, ждали 3", n)
		}
	})
}

// plan_keyboard_only: отметить, добавить, отменить и вынуть без мыши.
func TestBrowserPlanKeyboardOnlyDOSKA76(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, true, 12)
		u.login()
		u.open("/sprints/plan")
		u.wait("экран", `!!document.querySelector("[data-plan]")`)
		// j: курсор на первую строку бэклога, x отмечает; повторить для второй; a — в выбранный спринт.
		u.key("j")
		u.key("x")
		u.key("j")
		u.key("x")
		u.wait("две отмечены", `document.querySelectorAll("input.pick:checked").length === 2`)
		u.key("a")
		u.waitToast("2 tasks added to Sprint 4", false)
		added := 0
		for _, tk := range []*service.TaskDTO{w.b1, w.b2, w.b3} {
			if got := u.get(tk.ID); got.SprintID != nil && *got.SprintID == w.cur.ID {
				added++
			}
		}
		if added != 2 {
			u.Errorf("в спринте %d из 2 отмеченных", added)
		}
		u.key("Ctrl+Z")
		u.waitToast("Undone", false)
		for _, tk := range []*service.TaskDTO{w.b1, w.b2, w.b3} {
			if got := u.get(tk.ID); got.SprintID != nil {
				u.Errorf("%s осталась в спринте после отмены", tk.Title)
			}
		}
		// Delete на строке спринта: курсор идёт j до строки To Do.
		cur := u.planRow(w.todo.ID) + ".kb-cur"
		for i := 0; i < 15 && u.count(cur) == 0; i++ {
			u.key("j")
		}
		if u.count(cur) == 0 {
			u.Fatalf("курсор не дошёл до строки спринта")
		}
		u.key("Delete")
		u.waitToast(" left Sprint 4", false)
		if got := u.get(w.todo.ID); got.SprintID != nil {
			u.Errorf("To Do осталась в спринте после Delete")
		}
	})
}

// WIP-лимит колонки правится в настройках процесса: сохранение, очистка и отказ на мусоре.
func TestBrowserSettingsWIPEditDOSKA76(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("WIP edit", laneStatuses, nil)
		u.projectWithWorkflow("we", "WipEdit", wf)
		u.login()
		u.open(fmt.Sprintf("/settings/workspace?wf=%d", wf))
		u.wait("редактор", `document.querySelectorAll("[data-statuses] tr").length > 0`)
		wipSel := func(key string) string {
			return `[data-statuses] tr[data-i="` + fmt.Sprint(u.jsInt(`[...document.querySelectorAll("[data-statuses] tr")].findIndex((r) => r.querySelector("input[data-f=key]").value === `+jsq(key)+`)`)) + `"] input[data-f=wip]`
		}
		wipOf := func(key string) *int {
			var w struct {
				Statuses []struct {
					Key string `json:"key"`
					WIP *int   `json:"wip"`
				} `json:"statuses"`
			}
			u.api("GET", fmt.Sprintf("/api/workflows/%d", wf), nil, &w)
			for _, s := range w.Statuses {
				if s.Key == key {
					return s.WIP
				}
			}
			u.Fatalf("статуса %s нет", key)
			return nil
		}
		if g := wipOf("doing"); g == nil || *g != 1 {
			u.Fatalf("исходный лимит doing: %v", g)
		}
		u.fill(wipSel("doing"), "4")
		u.fill(wipSel("review"), "2")
		u.wait("процесс изменён", `document.querySelector("#workflows [data-state]").classList.contains("dirty")`)
		u.click("#workflows [data-save]")
		u.wait("сохранено", `!document.querySelector("#workflows [data-state]").classList.contains("dirty")`)
		if g := wipOf("doing"); g == nil || *g != 4 {
			u.Errorf("лимит doing после правки: %v", g)
		}
		if g := wipOf("review"); g == nil || *g != 2 {
			u.Errorf("лимит review после правки: %v", g)
		}
		u.fill(wipSel("doing"), "")
		u.wait("процесс изменён", `document.querySelector("#workflows [data-state]").classList.contains("dirty")`)
		u.click("#workflows [data-save]")
		u.wait("сохранено", `!document.querySelector("#workflows [data-state]").classList.contains("dirty")`)
		if g := wipOf("doing"); g != nil {
			u.Errorf("лимит doing не снят: %d", *g)
		}
	})
}

// Сброс строки панели бэклога на колонку: страница устарела, спринт уже закрыт — отказ сервера
// показан тостом, задача в спринт не попала.
func TestBrowserBoardBacklogDropRefusedDOSKA76(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Панель", laneStatuses, nil)
		u.projectWithWorkflow("bd", "Drop refused", wf)
		sp := u.sprint("", "Sprint R", nil)
		u.startSprint(sp.ID)
		u.task("bd", "On the board", map[string]any{"sprint": id(sp.ID), "status": "ready"})
		stale := u.task("bd", "Waits in backlog", nil)
		u.login()
		u.open("/?project=bd")
		u.wait("панель бэклога", `document.querySelectorAll(".yt-bl-row").length === 1`)
		u.api("POST", "/api/sprints/"+id(sp.ID)+"/complete", map[string]any{"move_to": "backlog"}, nil)
		var r struct{ Accepted bool }
		u.js(fmt.Sprintf(`((src, dst) => {
  const row = document.querySelector(src), col = document.querySelector(dst);
  const dt = new DataTransfer();
  const fire = (el, type) => { const ev = new DragEvent(type, {bubbles: true, cancelable: true, dataTransfer: dt}); el.dispatchEvent(ev); return ev.defaultPrevented; };
  fire(row, "dragstart"); fire(col, "dragenter");
  const accepted = fire(col, "dragover"); if (accepted) fire(col, "drop"); fire(row, "dragend");
  return {Accepted: accepted}; })(%s, %s)`, jsq(fmt.Sprintf(`.yt-bl-row[data-id="%d"]`, stale.ID)), jsq(`.col[data-drop-status="ready"]`)), &r)
		if !r.Accepted {
			u.Fatalf("колонка To Do не приняла строку")
		}
		u.waitToast("is closed: its tasks are frozen", true)
		if got := u.get(stale.ID); got.SprintID != nil {
			u.Errorf("задача попала в спринт: %v", got.SprintID)
		}
	})
}
