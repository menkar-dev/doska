package web

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

type createForm struct {
	Sprints   []createSprint
	Assignees []string // the owner account first, then known names
	States    string   // JSON for app.js: project to "backlog"/"sprint" statuses, the landing one first
}

// Value goes to the API; Enters: the issue lands in the sprint itself, not just the "next" mark.
type createSprint struct {
	Value, Name string
	ID          int64
	Enters      bool
}

type createState struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Initial bool   `json:"initial,omitempty"` // the create call accepts it; others are reached by a move right after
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

// Relies on sprintOrder: the first planned sprint past the demo one is "next".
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
		all, _ := a.svc.Workflows().Models(ctx)
		// a simple project's columns take cards on its own board, not on everyone's
		for _, w := range all {
			if w.Project == "" {
				wfs = append(wfs, w)
			}
		}
	}
	open := map[string]bool{}
	for _, w := range wfs {
		entry := w.EntryStatuses(sprint != nil)
		// a simple project's own columns all take cards, the closed ones too
		if w.Project != "" && len(entry) > 0 {
			entry = append(entry[:1:1], slices.DeleteFunc(slices.Clone(w.Statuses), func(s workflow.WStatus) bool { return s.Key == entry[0].Key })...)
		}
		for i, s := range entry {
			open[s.Key] = open[s.Key] || i == 0 || s.Category == "backlog" || may(service.PermTransition)
		}
	}
	for _, c := range cols {
		c.Add = open[c.Key]
	}
}
