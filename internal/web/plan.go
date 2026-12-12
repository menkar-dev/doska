package web

// Экран планирования спринта. Страница только показывает решённое сервером: правила
// «спринт ⇔ статус» живут в sprintMoveStatus.

import (
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/menkar-dev/doska/internal/view"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// planRow — строка спринта: задача и можно ли её вынуть в бэклог.
type planRow struct {
	T       *store.Task
	NoLeave bool   // сервер не пустит в бэклог: сделанная или начатая
	Why     string // почему; подсказка кнопки
}

// planCap — полоса ёмкости; проценты — доля шкалы (см. capScale).
type planCap struct {
	Done, Open       int     // SP: сделано и открыто в спринте
	Capacity         *int    // ёмкость спринта; нет — нет и красной риски
	Velocity         float64 // среднее «сделано» трёх последних закрытых; 0 — закрытых нет
	History          []int   // «сделано» по тем трём спринтам, старые слева
	Scale            float64
	DonePct, OpenPct string
	VelPct, LimPct   string
}

// planBacklogLimit — сколько строк бэклога показывать сразу; остальное — «Show all».
const planBacklogLimit = 50

// capScale — шкала полосы: самое большое из объёма, ёмкости и velocity с запасом 15%,
// чтобы риски не прилипали к правому краю. Та же формула в plan.js.
func capScale(vals ...float64) float64 {
	m := 0.0
	for _, v := range vals {
		m = math.Max(m, v)
	}
	return m * 1.15
}

func pctOf(v, scale float64) string {
	if scale <= 0 {
		return "0"
	}
	return strconv.FormatFloat(math.Min(100, v*100/scale), 'f', 1, 64)
}

func (a *app) pagePlan(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	c := a.common(r, "sprints", "title.plan")
	c.Scripts = []string{"/static/plan.js"}
	open, err := a.store.Sprints(ctx, false) // идущий, затем запланированные по дате
	if err != nil {
		uiErr(w, r, err)
		return
	}
	data := struct {
		common
		Tabs           []*store.Sprint
		Sel            *store.Sprint
		Rows           []planRow
		Backlog        []*store.Task
		BacklogTotal   int
		BacklogSP      int
		BacklogNoEst   int
		ShowAll        bool
		Project        string
		Cap            planCap
		NextSprintName string
	}{common: c, Tabs: open, Project: q.Get("project"), ShowAll: truthy(q.Get("all")), NextSprintName: store.NextSprintName(a.store.DB)}
	// Без параметра — идущий, если его нет — ближайший запланированный (первый в порядке).
	want, _ := strconv.ParseInt(q.Get("sprint"), 10, 64)
	for _, sp := range open {
		if sp.ID == want {
			data.Sel = sp
		}
	}
	if data.Sel == nil && len(open) > 0 {
		data.Sel = open[0]
	}
	if data.Sel != nil {
		tasks, err := a.store.SprintTasks(ctx, data.Sel.ID)
		if err != nil {
			uiErr(w, r, err)
			return
		}
		wfs := map[int64]*workflow.Workflow{}
		lang := langOf(r)
		for _, t := range tasks {
			row := planRow{T: t}
			wf := wfs[t.WorkflowID]
			if wf == nil {
				if wf, err = a.store.Workflow(ctx, t.WorkflowID); err != nil {
					uiErr(w, r, err)
					return
				}
				wfs[t.WorkflowID] = wf
			}
			// Причина — словами процесса самой задачи: в спринте их несколько.
			why := func(key string, args ...any) string {
				return i18n.TrWith(lang, key, workflow.NamesOfWorkflow(wf, lang), args...)
			}
			if workflow.IsClosed(t.Category) {
				row.NoLeave, row.Why = true, why("plan.why.done")
				if t.Category == "cancelled" {
					row.Why = why("plan.why.cancelled")
				}
			} else if _, lerr := issue.SprintMoveStatus(wf, t.Placed(), nil); lerr != nil {
				row.NoLeave, row.Why = true, why("plan.why.via_todo", t.StatusLabel)
			}
			data.Rows = append(data.Rows, row)
		}
		vel, err := view.VelocityOf(ctx, a.store, 3)
		if err != nil {
			uiErr(w, r, err)
			return
		}
		cp := planCap{Done: data.Sel.DonePoints, Open: data.Sel.Points - data.Sel.DonePoints, Capacity: data.Sel.Capacity, Velocity: vel.Average}
		for _, s := range vel.Sprints {
			cp.History = append(cp.History, s.Done)
		}
		limit := 0.0
		if cp.Capacity != nil {
			limit = float64(*cp.Capacity)
		}
		cp.Scale = capScale(float64(data.Sel.Points), limit, cp.Velocity)
		cp.DonePct, cp.OpenPct = pctOf(float64(cp.Done), cp.Scale), pctOf(float64(cp.Open), cp.Scale)
		cp.VelPct, cp.LimPct = pctOf(cp.Velocity, cp.Scale), pctOf(limit, cp.Scale)
		data.Cap = cp
	}
	// Бэклог — открытые задачи вне спринтов в порядке ранга; проект — фильтр.
	bf := store.Filter{Sprint: "none", Category: []string{"backlog", "active", "waiting"}, Sort: "rank", Project: data.Project}
	all, err := a.store.List(ctx, bf)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	for _, t := range all {
		if t.Points != nil {
			data.BacklogSP += *t.Points
		} else {
			data.BacklogNoEst++
		}
	}
	data.BacklogTotal = len(all)
	if !data.ShowAll && len(all) > planBacklogLimit {
		all = all[:planBacklogLimit]
	}
	data.Backlog = all
	a.render(w, a.pg(r).plan, data)
}

// shortDate — «Dec 1» для шапки спринта (интерфейс английский).
func shortDate(d string) string {
	t, err := time.Parse(store.DateLayout, d)
	if err != nil {
		return d
	}
	return t.Format("Jan 2")
}
