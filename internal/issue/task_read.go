package issue

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Тот же отказ у невидимой.
func TaskNotFound(id int64) error { return i18n.NotFound("err.nf.issue_id", id) }

func LoadTask(ctx context.Context, r TaskRepo, id int64, canSee func(project string) bool) (*Task, error) {
	t, found, err := r.Task(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found || !canSee(t.Project) {
		return nil, TaskNotFound(id)
	}
	return t, nil
}

// Номер невидимой отдаётся как есть (дальше «issue #N», как у несуществующей), ключ — отказ по ключу.
func ResolveVisible(ctx context.Context, r TaskRepo, ref string, canSee func(project string) bool) (int64, error) {
	id, err := r.ResolveRef(ctx, ref)
	if err != nil {
		return id, err
	}
	p, found, perr := r.ProjectOf(ctx, id)
	if perr != nil || !found || !canSee(p) {
		if n, nerr := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ref), "#")), 10, 64); nerr == nil && n == id {
			return id, nil
		}
		return 0, i18n.NotFound("err.nf.issue_key", NormKeyRef(ref))
	}
	return id, nil
}

// Задача из невидимого проекта остаётся пустой ссылкой без номера и текста.
func GroupLinks(links []TaskLink, canSee func(project string) bool) Relations {
	rel := Relations{Blocks: []Ref{}, BlockedBy: []Ref{}, RelatesTo: []Ref{}, Subtasks: []Ref{}, Duplicates: []Ref{}, DuplicatedBy: []Ref{}}
	for _, l := range links {
		r := l.Ref
		if !canSee(l.Project) {
			r = Ref{Hidden: true}
		}
		switch {
		case l.Kind == "blocks" && l.Outgoing:
			rel.Blocks = append(rel.Blocks, r)
		case l.Kind == "blocks":
			rel.BlockedBy = append(rel.BlockedBy, r)
		case l.Kind == "relates_to":
			rel.RelatesTo = append(rel.RelatesTo, r)
		case l.Kind == "parent" && l.Outgoing:
			rel.Subtasks = append(rel.Subtasks, r)
		case l.Kind == "parent":
			rr := r
			rel.Parent = &rr
		case l.Kind == "duplicates" && l.Outgoing:
			rel.Duplicates = append(rel.Duplicates, r)
		case l.Kind == "duplicates":
			rel.DuplicatedBy = append(rel.DuplicatedBy, r)
		}
	}
	return rel
}

// в архивном проекте — никуда; an open issue of a sprint gets to the backlog by leaving the sprint, not by a status
func AllowedFrom(w *workflow.Workflow, t *Task) []workflow.WStatus {
	out := []workflow.WStatus{}
	if !t.ProjectArchived {
		out = append(out, w.AllowedFrom(t.Status)...)
	}
	if t.SprintID != nil && !workflow.IsClosed(t.Category) {
		out = slices.DeleteFunc(out, func(s workflow.WStatus) bool { return w.OutOfSprint(&s) })
	}
	return out
}
