package web

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// createForm — чем заполнены списки диалога новой задачи.
type createForm struct {
	Sprints   []createSprint
	Assignees []string // кому можно назначить: владелец и известные имена
	States    string   // JSON для скрипта: проект → {"backlog": [...], "sprint": [...]}, первый статус — исходный
}

// createSprint — пункт списка спринтов. Value — то, что уходит в API; Enters — задача сразу встаёт в этот
// спринт, а не только получает отметку «следующий».
type createSprint struct {
	Value, Name string
	ID          int64
	Enters      bool
}

type createState struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Initial bool   `json:"initial,omitempty"` // в нём заводят, остальные — переходом сразу после создания
}

func (a *app) createForm(ctx context.Context, projects []*service.ProjectDTO, sprints []*service.SprintDTO) createForm {
	if !service.PrincipalOf(ctx).Anywhere(service.PermCreate) {
		return createForm{Assignees: a.assignees(ctx)}
	}
	return createForm{Sprints: createSprints(sprints), Assignees: a.assignees(ctx), States: a.createStates(ctx, projects)}
}

func (a *app) assignees(ctx context.Context) []string {
	names, _ := a.svc.Tasks().Assignees(ctx)
	out := []string{store.Owner()}
	for _, n := range names {
		if n != store.Owner() {
			out = append(out, n)
		}
	}
	return out
}

// createSprints — «текущий», «следующий» и прочие запланированные. Порядок sprints — sprintOrder, поэтому
// первый запланированный мимо демо и есть «следующий».
func createSprints(sprints []*service.SprintDTO) []createSprint {
	var cur, rest []createSprint
	next := createSprint{Value: "next"}
	for _, s := range sprints {
		x := createSprint{Value: strconv.FormatInt(s.ID, 10), Name: s.Name, ID: s.ID, Enters: true}
		switch {
		case s.Demo:
			rest = append(rest, x)
		case s.State == "active":
			x.Value = "current"
			cur = append(cur, x)
		case next.ID == 0:
			x.Value = "next"
			next = x
		default:
			rest = append(rest, x)
		}
	}
	return append(append(cur, next), rest...)
}

func (a *app) createStates(ctx context.Context, projects []*service.ProjectDTO) string {
	all := map[string]map[string][]createState{}
	byID := map[int64]map[string][]createState{}
	add := func(project string, w *workflow.Workflow) {
		if byID[w.ID] == nil {
			byID[w.ID] = map[string][]createState{"backlog": entryStates(w, false), "sprint": entryStates(w, true)}
		}
		all[project] = byID[w.ID]
	}
	if w, err := a.svc.Workflows().ProjectModel(ctx, ""); err == nil {
		add("", w)
	}
	for _, p := range projects {
		if p.Archived {
			continue
		}
		if m := byID[p.WorkflowID]; m != nil {
			all[p.Key] = m
			continue
		}
		if w, err := a.svc.Workflows().Model(ctx, p.WorkflowID); err == nil {
			add(p.Key, w)
		}
	}
	b, _ := json.Marshal(all)
	return string(b)
}

func entryStates(w *workflow.Workflow, inSprint bool) []createState {
	out := []createState{}
	for i, s := range w.EntryStatuses(inSprint) {
		out = append(out, createState{s.Key, s.Label, s.Category == "backlog" && i > 0})
	}
	return out
}

// markAddable отмечает колонки, где процесс пускает завести задачу. В закрытом спринте — ни одной.
func (a *app) markAddable(ctx context.Context, cols []*column, project string, sprint *service.SprintDTO) {
	if sprint != nil && sprint.State == "closed" {
		return
	}
	p := service.PrincipalOf(ctx)
	may := func(perm string) bool {
		if project != "" {
			return p.Can(perm, project)
		}
		return p.Anywhere(perm)
	}
	if !may(service.PermCreate) {
		return
	}
	var wfs []*workflow.Workflow
	if project != "" {
		if w, err := a.svc.Workflows().ProjectModel(ctx, project); err == nil {
			wfs = append(wfs, w)
		}
	} else {
		wfs, _ = a.svc.Workflows().Models(ctx)
	}
	open := map[string]bool{}
	for _, w := range wfs {
		for i, s := range w.EntryStatuses(sprint != nil) {
			open[s.Key] = open[s.Key] || i == 0 || s.Category == "backlog" || may(service.PermTransition)
		}
	}
	for _, c := range cols {
		c.Add = open[c.Key]
	}
}
