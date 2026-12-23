//go:build !prod

package store

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Detail собирает карточку так же, как TaskService, — для тестов хранилища; прод идёт через сервис.
func (s *Store) Detail(ctx context.Context, id int64) (*TaskDetail, error) {
	r := s.taskRepo()
	t, err := issue.LoadTask(ctx, r, id, func(p string) bool { return canSee(ctx, p) })
	if err != nil {
		return nil, err
	}
	w, found, err := workflowRepo{q: s.DB}.Workflow(ctx, t.WorkflowID)
	if err == nil && !found {
		err = i18n.NotFound("err.nf.workflow", t.WorkflowID)
	}
	if err != nil {
		return nil, err
	}
	links, err := r.Links(ctx, id)
	if err != nil {
		return nil, err
	}
	x, err := s.Extras(ctx, id)
	if err != nil {
		return nil, err
	}
	ws, err := s.WorklogRepo().TaskWorklogs(ctx, id)
	if err != nil {
		return nil, err
	}
	past, err := s.SprintRepo().PastSprints(ctx, id)
	if err != nil {
		return nil, err
	}
	return &TaskDetail{Task: *t, Sprints: issue.SprintPath(past, t), Relations: issue.GroupLinks(links, func(p string) bool { return canSee(ctx, p) }),
		Log: x.Log, Allowed: issue.AllowedFrom(w, t), Worklog: ws, Attachments: x.Attachments, Watchers: x.Watchers}, nil
}

// Summary — итоги для шапки бэклога по задачам списка.
func (s *Store) Summary(ctx context.Context, archivedProjects bool) (*Summary, error) {
	tasks, err := s.List(ctx, Filter{ArchivedProject: archivedProjects})
	if err != nil {
		return nil, err
	}
	return Summarize(tasks, archivedProjects), nil
}
