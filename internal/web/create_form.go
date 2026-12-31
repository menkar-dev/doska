package web

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

type createForm struct {
	Sprints   []createSprint
	Assignees []string // the owner account first, then known names
	States    string   // JSON for app.js: project to "backlog"/"sprint" statuses, the landing one first
	Custom    []createField
	Screens   bool                // the form asks the server which fields a project and type have
	People    map[string][]string // by project, for the user fields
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
	custom, screens := a.createFields(ctx)
	f := createForm{Sprints: createSprints(sprints), Assignees: a.assignees(ctx), States: a.createStates(ctx, projects), Custom: custom, Screens: screens}
	if slices.ContainsFunc(custom, func(c createField) bool { return c.Type == issue.TypeUser }) {
		f.People = map[string][]string{}
		for _, p := range projects {
			if !p.Archived {
				f.People[p.Key] = a.fieldPeople(ctx, p.Key)
			}
		}
	}
	return f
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
		if w.Project != "" {
			all[project] = ownStates(byID[w.ID], mayPlace(service.PrincipalOf(ctx), project))
		}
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

// a simple project's columns are taken by the create call itself, past the first one only with the right to move
func ownStates(by map[string][]createState, may bool) map[string][]createState {
	out := map[string][]createState{}
	for k, list := range by {
		if !may && len(list) > 1 {
			list = list[:1]
		}
		list = slices.Clone(list)
		for i := 1; i < len(list); i++ {
			list[i].Initial = true
		}
		out[k] = list
	}
	return out
}

// by role, or as the author of the card to be
func mayPlace(p *service.Principal, project string) bool {
	return p.Can(service.PermTransition, project) || p.CanAuthor(service.PermTransition, project)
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
		own := w.Project != ""
		if own && len(entry) > 0 {
			entry = append(entry[:1:1], slices.DeleteFunc(slices.Clone(w.Statuses), func(s workflow.WStatus) bool { return s.Key == entry[0].Key })...)
		}
		for i, s := range entry {
			// a full board takes new cards where work waits; the form still offers the other statuses
			if i > 0 && !own && s.Category != "backlog" && !s.Queue {
				continue
			}
			free := !own && (s.Category == "backlog" || may(service.PermTransition))
			open[s.Key] = open[s.Key] || i == 0 || free || own && mayPlace(p, project)
		}
		if !own && sprint != nil {
			for _, s := range w.EntryStatuses(false) {
				open[s.Key] = open[s.Key] || s.Category == "backlog"
			}
		}
	}
	for _, c := range cols {
		c.Add = open[c.Key]
	}
}
