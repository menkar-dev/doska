package issue

import (
	"context"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Правила чтения задач: NotFound и видимость, связи с обеих сторон, переходы из статуса.

// TaskNotFound — отказ «нет такой задачи»; тот же у невидимой.
func TaskNotFound(id int64) error { return i18n.NotFound("err.nf.issue_id", id) }

// LoadTask — задача по номеру; нет такой или проект не виден читающему — один и тот же отказ.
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

// ResolveVisible — номер задачи по ссылке; номер невидимой отдаётся как есть (дальше «issue #N», как у
// несуществующей), ключ невидимой — отказ по ключу.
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

// GroupLinks — связи задачи с её стороны. Задача за связью из невидимого проекта остаётся пустой ссылкой
// без номера и без текста.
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

// AllowedFrom — куда можно перевести задачу из её статуса; в архивном проекте — никуда.
func AllowedFrom(w *workflow.Workflow, t *Task) []workflow.WStatus {
	out := []workflow.WStatus{}
	if !t.ProjectArchived {
		out = append(out, w.AllowedFrom(t.Status)...)
	}
	return out
}
