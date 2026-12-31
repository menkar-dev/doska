package web

import (
	"context"
	"encoding/json"
	"log"
	"net/url"
	"sort"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

type listGroup struct {
	groupValue
	NoValue string // the message of the group without a value
	Tasks   []*store.Task
	More    []*store.Task // те же под тем же фильтром, но за обрезом страницы
	Points  int
	// все подзадачи, а не только попавшие в список
	EpicDone, EpicTotal int
	epicDoneN, epicN    int
}

// по очкам, а без оценок — по числу задач
func (g *listGroup) Pct() int {
	if g.EpicTotal > 0 {
		return g.EpicDone * 100 / g.EpicTotal
	}
	if g.epicN > 0 {
		return g.epicDoneN * 100 / g.epicN
	}
	return 0
}

// остальные параметры сохраняются
func groupURL(path string, q url.Values, mode string) string {
	n := url.Values{}
	for k, v := range q {
		n[k] = v
	}
	param := "group"
	if path == "/" {
		param = "lanes"
	}
	n.Set(param, mode)
	return path + "?" + n.Encode()
}

func groupSummary(gs []*listGroup) (tasks, points int) {
	for _, g := range gs {
		tasks += len(g.Tasks)
		points += g.Points
	}
	return
}

// none отдаёт nil; порядок внутри группы — как в списке
func (a *app) groupTasks(ctx context.Context, tasks []*store.Task, by *grouping) []*listGroup {
	if by == nil || len(tasks) == 0 {
		return nil
	}
	of := by.read(a, ctx, tasks)
	seen := map[string]*listGroup{}
	var order []*listGroup
	for _, t := range tasks {
		v := of(t)
		g := seen[v.Key]
		if g == nil {
			g = &listGroup{groupValue: v, NoValue: by.noneList}
			if e := v.Epic; e != nil {
				if r := e.Subtasks; r != nil {
					g.EpicDone, g.EpicTotal, g.epicDoneN, g.epicN = r.DonePoints, r.Points, r.Done, r.Total
				}
			}
			seen[v.Key] = g
			order = append(order, g)
		}
		g.Tasks = append(g.Tasks, t)
		if t.Points != nil {
			g.Points += *t.Points
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return order[i].before(order[j].groupValue) })
	return order
}

// родитель не эпик группу не заводит
func (a *app) epicsOf(ctx context.Context, tasks []*store.Task) map[int64]*store.Task {
	seen := map[int64]bool{}
	var ids []int64
	for _, t := range tasks {
		if t.Parent != 0 && !seen[t.Parent] {
			seen[t.Parent] = true
			ids = append(ids, t.Parent)
		}
	}
	out := map[int64]*store.Task{}
	if len(ids) == 0 {
		return out
	}
	ts, err := a.svc.Tasks().List(ctx, store.Filter{IDs: ids})
	if err != nil {
		if !i18n.Abandoned(ctx, err) {
			log.Printf("группировка списка: эпики: %v", err)
		}
		return out
	}
	types, err := a.store.Types(ctx)
	if err != nil {
		if !i18n.Abandoned(ctx, err) {
			log.Printf("group by epic: types: %v", err)
		}
		return out
	}
	for _, t := range ts {
		if types.Level(t.Type) == issue.LevelTop {
			out[t.ID] = t
		}
	}
	return out
}

// MoreJSON — то, что move.js берёт из строки, для задач без строки.
func (g *listGroup) MoreJSON() string {
	out := make([]map[string]any, len(g.More))
	for i, t := range g.More {
		sp := 0
		if t.Points != nil {
			sp = *t.Points
		}
		out[i] = map[string]any{"id": t.ID, "at": "", "type": t.Type, "handle": t.Handle(), "status": t.Status,
			"label": t.StatusLabel, "updated": t.UpdatedAt, "sp": sp, "title": t.Title}
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "[]"
	}
	return string(b)
}
