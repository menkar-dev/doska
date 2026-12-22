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

// CheckTaskWrite — запись в задачу: невидимая 404, у читателя 403.
func CheckTaskWrite(ctx context.Context, tasks TaskProjects, rights ProjectRights, id int64) error {
	if !rights.Scoped(ctx) {
		return nil
	}
	p, err := seeTask(ctx, tasks, rights, id)
	if err != nil {
		return err
	}
	return RequireWrite(true, rights.CanWrite(ctx, p), p)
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

// CheckWorklogWrite — запись в задачу записи журнала работ.
func CheckWorklogWrite(ctx context.Context, r WorklogRepo, tasks TaskProjects, rights ProjectRights, id int64) error {
	if !rights.Scoped(ctx) {
		return nil
	}
	task, err := taskOfWorklog(ctx, r, id)
	if err != nil {
		return err
	}
	if err := seeOwner(ctx, tasks, rights, task, id); err != nil {
		return err
	}
	return CheckTaskWrite(ctx, tasks, rights, task)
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
