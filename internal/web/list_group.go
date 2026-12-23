package web

// Группировка списков задач (бэклог, задачи спринтов, результаты фильтра): по эпику,
// исполнителю или статусу. Выбор — параметр адреса group=, как lanes у доски.

import (
	"context"
	"log"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

// listGroup — одна группа списка.
type listGroup struct {
	Kind   string // epic | assignee | status | none (последняя группа «без эпика» / «не назначены»)
	Key    string // стабильный ключ для свёрнутого состояния
	Epic   *store.Task
	Name   string // исполнитель или имя статуса
	Color  string
	Tasks  []*store.Task
	Points int
	// Прогресс эпика целиком: все его подзадачи, а не только попавшие в список.
	EpicDone, EpicTotal int
	epicDoneN, epicN    int
}

// Pct — прогресс эпика: по очкам, а без оценок — по числу задач.
func (g *listGroup) Pct() int {
	if g.EpicTotal > 0 {
		return g.EpicDone * 100 / g.EpicTotal
	}
	if g.epicN > 0 {
		return g.epicDoneN * 100 / g.epicN
	}
	return 0
}

// listGroupMode — режим из адреса; незнакомое значение — без группировки.
func listGroupMode(v string) string {
	switch v {
	case "epic", "assignee", "status":
		return v
	}
	return "none"
}

// groupURL — адрес страницы с другим режимом; остальные параметры сохраняются.
func groupURL(path string, q url.Values, mode string) string {
	n := url.Values{}
	for k, v := range q {
		n[k] = v
	}
	if mode == "none" {
		n.Del("group")
	} else {
		n.Set("group", mode)
	}
	if len(n) == 0 {
		return path
	}
	return path + "?" + n.Encode()
}

func groupSummary(gs []*listGroup) (tasks, points int) {
	for _, g := range gs {
		tasks += len(g.Tasks)
		points += g.Points
	}
	return
}

// groupTasks раскладывает задачи по группам; mode none отдаёт nil. Порядок задач
// внутри группы — как в списке. Группа «без эпика» / «не назначены» всегда последняя.
func (a *app) groupTasks(ctx context.Context, tasks []*store.Task, mode string) []*listGroup {
	if mode == "none" || len(tasks) == 0 {
		return nil
	}
	by := map[string]*listGroup{}
	var order []*listGroup
	var epics map[int64]*store.Task
	if mode == "epic" {
		epics = a.epicsOf(ctx, tasks)
	}
	statusPos := map[string]int{}
	if mode == "status" {
		wfs, err := a.svc.Workflows().Views(ctx)
		if err != nil {
			if !i18n.Abandoned(ctx, err) {
				log.Printf("группировка списка: процессы: %v", err)
			}
		}
		for _, w := range wfs {
			for i, st := range w.Statuses {
				if p, ok := statusPos[st.Key]; !ok || i < p {
					statusPos[st.Key] = i
				}
			}
		}
	}
	for _, t := range tasks {
		var kind, key, name string
		var epic *store.Task
		switch mode {
		case "epic":
			if e := epics[t.Parent]; e != nil {
				kind, key, epic = "epic", "e"+strconv.FormatInt(e.ID, 10), e
			} else {
				kind, key = "none", "none"
			}
		case "assignee":
			if t.Assignee != "" {
				kind, key, name = "assignee", "a:"+t.Assignee, t.Assignee
			} else {
				kind, key = "none", "none"
			}
		default:
			kind, key, name = "status", "s:"+t.Status, t.StatusLabel
		}
		g := by[key]
		if g == nil {
			g = &listGroup{Kind: kind, Key: key, Epic: epic, Name: name}
			switch {
			case epic != nil:
				if r := epic.Subtasks; r != nil {
					g.EpicDone, g.EpicTotal, g.epicDoneN, g.epicN = r.DonePoints, r.Points, r.Done, r.Total
				}
				g.Color = epic.ProjectColor
			case kind == "status":
				g.Color = t.StatusColor
			}
			by[key] = g
			order = append(order, g)
		}
		g.Tasks = append(g.Tasks, t)
		if t.Points != nil {
			g.Points += *t.Points
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		x, y := order[i], order[j]
		if (x.Kind == "none") != (y.Kind == "none") {
			return y.Kind == "none"
		}
		switch x.Kind {
		case "epic":
			if x.Epic.Rank != y.Epic.Rank {
				return x.Epic.Rank < y.Epic.Rank
			}
			return x.Epic.ID < y.Epic.ID
		case "status":
			px, okx := statusPos[strings.TrimPrefix(x.Key, "s:")]
			py, oky := statusPos[strings.TrimPrefix(y.Key, "s:")]
			if okx != oky {
				return okx
			}
			if px != py {
				return px < py
			}
		}
		return strings.ToLower(x.Name) < strings.ToLower(y.Name)
	})
	return order
}

// epicsOf — эпики-родители задач одним запросом; родитель не эпик (история под
// историей) группу не заводит.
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
	for _, t := range ts {
		if t.Type == "epic" {
			out[t.ID] = t
		}
	}
	return out
}
