//go:build ui

package web

// UI-тесты экрана планирования спринта (/sprints/plan). Названия — из спецификации
// docs/youtrack-ux-spec.md §1.5.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// planWorld — процесс «Doska», закрытый спринт с velocity, идущий «Sprint 4» с
// ёмкостью, запланированный «Sprint 5»; в бэклоге три задачи двух проектов.
type planWorld struct {
	cur, next       *store.Sprint
	todo, wip, done *service.TaskDTO // в Sprint 4
	b1, b2, b3      *service.TaskDTO // в бэклоге: 3 SP, 5 SP, без оценки
	workflowID      int64
}

func planSetup(u *U, withHistory bool, capacity any) *planWorld {
	f := store.DoskaFlow()
	wf := u.workflow(f.Name, f.Statuses, f.Transitions)
	u.projectWithWorkflow("alpha", "Alpha", wf)
	u.projectWithWorkflow("beta", "Beta", wf)
	w := &planWorld{workflowID: wf}
	if withHistory {
		old := u.sprint("alpha", "Old sprint", nil)
		u.startSprint(old.ID)
		d := u.task("alpha", "Shipped long ago", map[string]any{"sprint": old.ID, "estimate": 5})
		u.patch(d.ID, map[string]any{"status": "in_progress"})
		u.patch(d.ID, map[string]any{"status": "done"})
		u.api("POST", "/api/sprints/"+id(old.ID)+"/complete", map[string]any{"move_to": "backlog"}, nil)
	}
	w.cur = u.sprint("alpha", "Sprint 4", map[string]any{"capacity": capacity})
	u.startSprint(w.cur.ID)
	w.next = u.sprint("alpha", "Sprint 5", map[string]any{"start_date": "2026-12-20"})
	w.todo = u.task("alpha", "Ready one", map[string]any{"sprint": w.cur.ID, "estimate": 2})
	w.wip = u.task("alpha", "Started one", map[string]any{"sprint": w.cur.ID, "status": "in_progress", "estimate": 3})
	w.done = u.task("beta", "Finished one", map[string]any{"sprint": w.cur.ID, "status": "in_progress", "estimate": 1})
	u.patch(w.done.ID, map[string]any{"status": "done"})
	w.b1 = u.task("alpha", "Backlog one", map[string]any{"estimate": 3})
	w.b2 = u.task("beta", "Backlog two", map[string]any{"estimate": 5})
	w.b3 = u.task("alpha", "Backlog three", nil)
	return w
}

const planRowSel = `.sp-panel[data-plan-side=backlog] .sp-row`

const sprintRowSel = `.sp-panel[data-plan-side=sprint] .sp-row[data-id]`

// plan_renders_both_panels: оба списка и счётчики SP совпадают с API.
func TestBrowserPlanRendersBothPanelsDOSKA49(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, true, 12)
		u.login()
		u.open("/sprints/plan")
		u.wait("экран", `!!document.querySelector("[data-plan]")`)
		if n := u.count(planRowSel); n != 3 {
			u.Errorf("строк бэклога %d, ждали 3", n)
		}
		if h := u.text(`.sp-panel[data-plan-side=backlog] h2`); !strings.Contains(h, "3 issues · 8 SP") {
			u.Errorf("шапка бэклога: %q", h)
		}
		if n := u.count(sprintRowSel); n != 3 {
			u.Errorf("строк спринта %d, ждали 3", n)
		}
		sp := u.getSprint(w.cur.ID)
		if got := u.jsInt(`[...document.querySelectorAll(` + jsq(sprintRowSel) + `)].reduce((s, r) => s + Number(r.dataset.sp), 0)`); got != sp.Points {
			u.Errorf("SP в спринте на экране %d, в API %d", got, sp.Points)
		}
		if !strings.Contains(u.text(`.cap-legend`), fmt.Sprintf("Done %d", sp.DonePoints)) {
			u.Errorf("легенда: %q", u.text(`.cap-legend`))
		}
		// «KEY Название», не #номер; ссылка ведёт на /browse/KEY.
		first := planRowSel + `[data-id="` + id(w.b1.ID) + `"]`
		if k := u.text(first + " a.tid"); k != u.get(w.b1.ID).Key || strings.HasPrefix(k, "#") {
			u.Errorf("ключ в строке: %q", k)
		}
		if h := u.jsStr(`document.querySelector(` + jsq(first+" a.tid") + `).getAttribute("href")`); h != "/browse/"+u.get(w.b1.ID).Key {
			u.Errorf("ссылка: %q", h)
		}
		// Вкладки: идущий и запланированный; «Sprint 5» открывает его в правой панели.
		if got := u.text(`.yt-seg`); !strings.Contains(got, "Sprint 4 · active") || !strings.Contains(got, "Sprint 5 · planned") {
			u.Errorf("вкладки: %q", got)
		}
		u.nav(func() { u.click(`.yt-seg a[href*="sprint=` + id(w.next.ID) + `"]`) })
		u.wait("Sprint 5", `document.querySelector(".sp-panel[data-plan-side=sprint] h2").textContent.includes("Sprint 5")`)
		// Фильтр проекта: только beta.
		u.open("/sprints/plan?project=beta")
		if n := u.count(planRowSel); n != 1 {
			u.Errorf("фильтр проекта: %d строк", n)
		}
	})
}

// plan_capacity_markers: красная риска capacity и пунктирная velocity на месте; нет
// ёмкости или закрытых спринтов — нет и риски.
func TestBrowserPlanCapacityMarkersDOSKA49(t *testing.T) {
	uiTest(t, func(u *U) {
		planSetup(u, true, 12)
		u.login()
		u.open("/sprints/plan")
		if u.count(".cap-bar b.lim") != 1 || u.count(".cap-bar b.vel") != 1 {
			u.Errorf("риски: lim=%d vel=%d", u.count(".cap-bar b.lim"), u.count(".cap-bar b.vel"))
		}
		if t := u.jsStr(`document.querySelector(".cap-bar b.vel").title`); t != "Velocity: 5 SP" {
			u.Errorf("velocity: %q", t)
		}
	})
	uiTest(t, func(u *U) {
		planSetup(u, false, nil)
		u.login()
		u.open("/sprints/plan")
		u.wait("экран", `!!document.querySelector(".cap-bar")`)
		if u.count(".cap-bar b.lim") != 0 || u.count(".cap-bar b.vel") != 0 {
			u.Errorf("без данных риски не рисуются: lim=%d vel=%d", u.count(".cap-bar b.lim"), u.count(".cap-bar b.vel"))
		}
	})
}

// plan_mobile_no_hscroll: на 390 и на 1440 страница не едет вбок, панели друг под
// другом.
func TestBrowserPlanMobileNoHScrollDOSKA49(t *testing.T) {
	uiTest(t, func(u *U) {
		planSetup(u, true, 12)
		u.login()
		for _, w := range []int{390, 1440} {
			u.viewport(w, 900)
			u.open("/sprints/plan")
			u.wait("экран", `!!document.querySelector("[data-plan]")`)
			if over := u.jsInt(`document.documentElement.scrollWidth - innerWidth`); over > 0 {
				u.Errorf("%d px: страница шире окна на %d", w, over)
			}
		}
		u.viewport(390, 900)
		u.open("/sprints/plan")
		if !u.jsBool(`(() => { const a = document.querySelector(".sp-panel[data-plan-side=backlog]").getBoundingClientRect(), b = document.querySelector(".sp-panel[data-plan-side=sprint]").getBoundingClientRect(); return b.top >= a.bottom - 1; })()`) {
			u.Errorf("на телефоне панели должны идти одна под другой, бэклог первым")
		}
	})
}

// форма создания по умолчанию кладёт в Backlog даже при идущем спринте;
// тост называет задачу и место со ссылкой «Open», новая строка подсвечена.
func TestBrowserCreateDefaultsToBacklogDOSKA61(t *testing.T) {
	uiTest(t, func(u *U) {
		planSetup(u, false, 10)
		u.login()
		for _, page := range []string{"/", "/backlog"} {
			u.open(page)
			u.click("#main [data-new=issue]:not([data-parent])")
			u.wait("диалог открыт", `document.querySelector("#dlg-issue").open`)
			f := `#dlg-issue `
			if v := u.jsStr(`document.querySelector(` + jsq(f+"select[name=sprint]") + `).value`); v != "" {
				u.Errorf("%s: спринт по умолчанию %q, ждали Backlog", page, v)
			}
			u.fill(f+"input[name=title]", "Created from "+page)
			u.setValue(f+"select[name=project]", "alpha")
			u.click(f + "button.primary")
			u.waitToast("in Backlog", false)
			var list struct {
				Tasks []service.TaskDTO `json:"items"`
			}
			u.api("GET", "/api/tasks?backlog=1&project=alpha", nil, &list)
			var tk *service.TaskDTO
			for i := range list.Tasks {
				if list.Tasks[i].Title == "Created from "+page {
					tk = &list.Tasks[i]
				}
			}
			if tk == nil || tk.SprintID != nil {
				u.Fatalf("%s: задача не в бэклоге: %+v", page, tk)
			}
			if txt := u.toast(); !strings.Contains(txt, "Created "+tk.Key+" Created from "+page) {
				u.Errorf("%s: тост %q", page, txt)
			}
			if h := u.jsStr(`document.querySelector("#toast a").getAttribute("href")`); h != "/browse/"+tk.Key {
				u.Errorf("%s: ссылка тоста %q", page, h)
			}
			if page == "/backlog" {
				u.wait("новая строка подсвечена", `!!document.querySelector('li.row.just-created[data-id="`+id(tk.ID)+`"]')`)
			}
		}
		// Явный выбор спринта работает, тост называет его.
		u.click("#main [data-new=issue]:not([data-parent])")
		u.wait("диалог открыт", `document.querySelector("#dlg-issue").open`)
		f := `#dlg-issue `
		u.fill(f+"input[name=title]", "Straight into the sprint")
		u.setValue(f+"select[name=project]", "alpha")
		u.setValue(f+"select[name=sprint]", "current")
		u.click(f + "button.primary")
		u.waitToast("in Sprint 4", false)
	})
}
