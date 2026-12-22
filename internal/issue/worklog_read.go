package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Правила чтения и прав учёта времени: запись журнала видна и доступна по проекту её задачи.

// seeTask — проект видимой задачи; невидимая отвечает как несуществующая.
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

// seeOwner — запись задачи (вложение, комментарий, работа) с номером id: у невидимой задачи она отвечает как
// несуществующая запись. Номер задачи в отказе выдал бы, что запись есть и к какой задаче она относится.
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

// CheckTask — запись в задачу с правами perms: невидимая — 404 как несуществующая, без права — 403 с его именем.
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

// checkItem — правка или удаление записи задачи (комментарий, вложение, работа) с номером ref: у невидимой задачи
// запись отвечает как несуществующая; своя — по праву comment, чужую удаляет только интерфейс и по праву delete
// (чужую по токену и правку чужой отклоняет домен).
// Возвращает, можно ли трогать чужие записи (anyAuthor правил домена).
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

// taskOfWorklog — задача записи; нет такой записи — отказ по номеру.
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

// CheckWorklogDelete — удаление записи журнала работ: правила checkItem.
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

// LoadWorklog — запись журнала работ; запись невидимой задачи отвечает как несуществующая запись.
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

// TaskWorklogs — журнал работ видимой задачи, свежие сверху.
func TaskWorklogs(ctx context.Context, r WorklogRepo, tasks TaskProjects, rights ProjectRights, task int64) ([]*Worklog, error) {
	if _, err := seeTask(ctx, tasks, rights, task); err != nil {
		return nil, err
	}
	return r.TaskWorklogs(ctx, task)
}

// checked — пишущий, чьи права надо проверять: без пишущего и у администратора проверок нет, и запись не ищут
// (отказ «не найдено» остаётся за доменом).
func checked(ctx context.Context, rights ProjectRights) *Principal {
	if w := rights.Writer(ctx); w != nil && !w.Admin {
		return w
	}
	return nil
}
