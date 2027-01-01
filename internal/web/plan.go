package web

// The "sprint and status" rules live in sprintMoveStatus, the page only shows them.

import (
	"cmp"
	"context"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

type planRow struct {
	T       *store.Task
	NoLeave bool // the server will not take it to the backlog: done or started
	Why     string
	Via     string // the queue passed on the way to the backlog
}

type planRowGroup struct {
	G    *listGroup
	Rows []planRow
}

type planCap struct {
	Done, Open       int     // SP
	Capacity         *int    // without it there is no red mark
	Velocity         float64 // average of the last three closed, 0 if none
	History          []int   // oldest on the left
	Scale            float64
	DonePct, OpenPct string
	VelPct, LimPct   string
}

const planBacklogLimit = 50

const stripCookie = "tb_plan_strip"

type stripCell struct {
	To       string // sprint id or next
	Sprint   *service.SprintDTO
	Next     bool
	Load     int
	Capacity *int
}

// The running sprint, planned ones by date, then "Next", which is the nearest planned one when there is one.
func stripCells(open []*service.SprintDTO, marked int) []stripCell {
	sorted := slices.Clone(open)
	slices.SortStableFunc(sorted, func(a, b *service.SprintDTO) int {
		if (a.State == "active") != (b.State == "active") {
			if a.State == "active" {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.StartDate, b.StartDate), cmp.Compare(a.ID, b.ID))
	})
	next := stripCell{To: "next", Next: true, Load: marked}
	var cells []stripCell
	for _, sp := range sorted {
		c := stripCell{To: strconv.FormatInt(sp.ID, 10), Sprint: sp, Load: sp.Points, Capacity: sp.Capacity}
		cells = append(cells, c)
		if sp.State == "planned" && next.Sprint == nil {
			next.Sprint, next.Load, next.Capacity = sp, sp.Points, sp.Capacity
		}
	}
	return append(cells, next)
}

// 15% headroom, plan.js has the same formula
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
	c.Scripts = []string{"/static/groups.js", "/static/plan.js", "/static/move.js"}
	open, err := a.svc.Sprints().List(ctx, false)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	data := struct {
		common
		Tabs          []*service.SprintDTO
		Sel           *service.SprintDTO
		Rows          []planRow
		Backlog       []*store.Task
		Group         string
		BacklogGroups []*listGroup
		Next          nextGroup
		RowGroups     []planRowGroup
		BacklogTotal  int
		BacklogSP     int
		BacklogNoEst  int
		ShowAll       bool
		Project       string
		Cap           planCap
		StripOn       bool
		Strip         []stripCell // empty: the strip is off
	}{common: c, Tabs: open, Project: q.Get("project"), ShowAll: truthy(q.Get("all"))}
	gs := a.offered(ctx, a.groupings(ctx), c.Projects, q.Get("project"))
	by := gs.choice(r, "plan")
	data.Group, data.GroupFields = by.mode(), gs.Listed()
	// without the parameter the running sprint, else the nearest planned
	want, _ := strconv.ParseInt(q.Get("sprint"), 10, 64)
	for _, sp := range open {
		if sp.ID == want {
			data.Sel = sp
		}
	}
	if data.Sel == nil && len(open) > 0 {
		data.Sel = open[0]
		if own := slices.IndexFunc(open, func(sp *service.SprintDTO) bool { return !sp.Demo }); own >= 0 {
			data.Sel = open[own]
		}
	}
	if data.Sel != nil {
		tasks, err := a.svc.Sprints().Tasks(ctx, data.Sel.ID)
		if err != nil {
			uiErr(w, r, err)
			return
		}
		if data.Rows, err = a.planRows(ctx, langOf(r), tasks); err != nil {
			uiErr(w, r, err)
			return
		}
		if by != nil {
			byID := map[int64]planRow{}
			for _, row := range data.Rows {
				byID[row.T.ID] = row
			}
			for _, g := range a.groupTasks(ctx, tasks, by) {
				rg := planRowGroup{G: g}
				for _, t := range g.Tasks {
					rg.Rows = append(rg.Rows, byID[t.ID])
				}
				data.RowGroups = append(data.RowGroups, rg)
			}
		}
		vel, err := a.svc.Reports().Velocity(ctx, 3)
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
	bf := store.Filter{Sprint: "none", Category: []string{"backlog", "active", "waiting"}, Sort: "rank", Project: data.Project}
	all, err := a.svc.Tasks().List(ctx, bf)
	if err != nil {
		uiErr(w, r, err)
		return
	}
	if all, data.Next, err = a.splitNext(ctx, bf, all); err != nil {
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
	if ck, err := r.Cookie(stripCookie); err == nil && ck.Value == "1" {
		data.StripOn = true
		data.Strip = stripCells(open, data.Next.Points)
	}
	full := all
	if !data.ShowAll && len(all) > planBacklogLimit {
		all = all[:planBacklogLimit]
	}
	data.Backlog = all
	data.BacklogGroups = a.groupTasks(ctx, all, by)
	if data.Group == "epic" && len(full) > len(all) {
		rest := a.groupTasks(ctx, full[len(all):], by)
		for _, g := range data.BacklogGroups {
			if i := slices.IndexFunc(rest, func(x *listGroup) bool { return x.Key == g.Key }); i >= 0 {
				g.More = rest[i].Tasks
			}
		}
	}
	a.render(w, r, a.pg(r).plan, data)
}

func (a *app) planRows(ctx context.Context, lang string, tasks []*store.Task) ([]planRow, error) {
	wfs := map[int64]*workflow.Workflow{}
	var rows []planRow
	for _, t := range tasks {
		row := planRow{T: t}
		wf := wfs[t.WorkflowID]
		if wf == nil {
			var err error
			if wf, err = a.svc.Workflows().Model(ctx, t.WorkflowID); err != nil {
				return nil, err
			}
			wfs[t.WorkflowID] = wf
		}
		// in the words of the issue's own workflow, a sprint mixes several
		why := func(key string, args ...any) string {
			return i18n.TrWith(lang, key, workflow.NamesOfWorkflow(wf, lang), args...)
		}
		if workflow.IsClosed(t.Category) {
			row.NoLeave, row.Why = true, why("plan.why.done")
			if t.Category == "cancelled" {
				row.Why = why("plan.why.cancelled")
			}
		} else if to, lerr := issue.SprintMoveStatus(wf, t.Placed(), nil); lerr != nil {
			row.NoLeave, row.Why = true, why("plan.why.via_todo", t.StatusLabel)
		} else if to != "" {
			row.Via = viaLabel(wf, t)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func shortDate(d string) string {
	t, err := time.Parse(store.DateLayout, d)
	if err != nil {
		return d
	}
	return t.Format("Jan 2")
}

// The queue a started issue passes on its way to the backlog, "" when it goes directly or cannot.
func viaLabel(wf *workflow.Workflow, t *store.Task) string {
	to, err := issue.SprintMoveStatus(wf, t.Placed(), nil)
	if err != nil || to == "" || wf.CanMove(t.Status, to) {
		return ""
	}
	if via, _ := wf.SprintLeaveVia(t.Status); via != "" {
		return wf.Status(via).Label
	}
	return ""
}
