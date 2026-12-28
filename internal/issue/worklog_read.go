package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Невидимая отвечает как несуществующая.
func seeTask(ctx context.Context, tasks TaskProjects, rights ProjectRights, id int64) (string, error) {
	project, found, err := tasks.ProjectOf(ctx, id)
	if err != nil {
		return "", err
	}
	if !found || !rights.CanSee(ctx, project) {
		return "", TaskNotFound(id)
	}
	return project, nil
}

// Номер задачи в отказе выдал бы, что запись есть и к какой задаче относится.
func seeOwner(ctx context.Context, tasks TaskProjects, rights ProjectRights, task, id int64) error {
	project, found, err := tasks.ProjectOf(ctx, task)
	if err != nil {
		return err
	}
	if !found || !rights.CanSee(ctx, project) {
		return i18n.NotFound("err.nf.ref", id)
	}
	return nil
}

// Невидимая — 404, без права — 403.
func CheckTask(ctx context.Context, tasks TaskProjects, rights ProjectRights, id int64, perms ...string) error {
	w := checked(ctx, rights)
	if w == nil {
		return nil
	}
	project, found, err := tasks.ProjectOf(ctx, id)
	if err != nil {
		return err
	}
	if !found || !w.CanSee(project) {
		return TaskNotFound(id)
	}
	for _, perm := range perms {
		if !w.Can(perm, project) {
			return ForbiddenTaskPerm(perm, id, project)
		}
	}
	return nil
}

// Своя запись — по праву comment, чужую удаляет только интерфейс и по праву delete. Возвращает anyAuthor для правил домена.
func checkItem(ctx context.Context, tasks TaskProjects, rights ProjectRights, task, ref int64, itemAuthor, author string, del, ui bool) (bool, error) {
	w := checked(ctx, rights)
	if w == nil {
		return ui, nil
	}
	project, found, err := tasks.ProjectOf(ctx, task)
	if err != nil {
		return false, err
	}
	if !found || !w.CanSee(project) {
		return false, i18n.NotFound("err.nf.ref", ref)
	}
	perm := PermComment
	if del && ui && itemAuthor != AuthorOr(author) {
		perm = PermDelete
	}
	if !w.Can(perm, project) {
		return false, ForbiddenTaskPerm(perm, task, project)
	}
	return ui && w.Can(PermDelete, project), nil
}

func taskOfWorklog(ctx context.Context, r WorklogRepo, id int64) (int64, error) {
	w, found, err := r.Worklog(ctx, id)
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, i18n.NotFound("err.nf.ref", id)
	}
	return w.TaskID, nil
}

func CheckWorklogDelete(ctx context.Context, r WorklogRepo, tasks TaskProjects, rights ProjectRights, id int64, author string, ui bool) (bool, error) {
	w, found, err := r.Worklog(ctx, id)
	if err != nil {
		return false, err
	}
	if !found {
		if checked(ctx, rights) == nil {
			return ui, nil
		}
		return false, i18n.NotFound("err.nf.ref", id)
	}
	return checkItem(ctx, tasks, rights, w.TaskID, id, w.Author, author, true, ui)
}

// Запись невидимой задачи отвечает как несуществующая.
func LoadWorklog(ctx context.Context, r WorklogRepo, tasks TaskProjects, rights ProjectRights, id int64) (*Worklog, error) {
	if rights.Scoped(ctx) {
		task, err := taskOfWorklog(ctx, r, id)
		if err != nil {
			return nil, err
		}
		if err := seeOwner(ctx, tasks, rights, task, id); err != nil {
			return nil, err
		}
	}
	w, found, err := r.Worklog(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, i18n.NotFound("err.nf.worklog", id)
	}
	return w, nil
}

func TaskWorklogs(ctx context.Context, r WorklogRepo, tasks TaskProjects, rights ProjectRights, task int64) ([]*Worklog, error) {
	if _, err := seeTask(ctx, tasks, rights, task); err != nil {
		return nil, err
	}
	return r.TaskWorklogs(ctx, task)
}

// У администратора проверок нет, и запись не ищут: «не найдено» остаётся за доменом.
func checked(ctx context.Context, rights ProjectRights) *Principal {
	if w := rights.Writer(ctx); w != nil && !w.Admin {
		return w
	}
	return nil
}
