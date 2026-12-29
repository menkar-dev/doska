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
	own, err := checkTask(ctx, tasks, rights, id, perms...)
	if own && err == nil {
		claim := claimOf(ctx)
		guard(ctx, func(ctx context.Context, tx TaskProjects) error {
			return CheckTask(claiming(ctx, claim), tx, rights, id, perms...)
		})
	}
	return err
}

// own: the answer depends on who the assignee or the author is.
func checkTask(ctx context.Context, tasks TaskProjects, rights ProjectRights, id int64, perms ...string) (own bool, err error) {
	w := checked(ctx, rights)
	if w == nil {
		return false, nil
	}
	project, found, err := tasks.ProjectOf(ctx, id)
	if err != nil {
		return false, err
	}
	if !found || !w.CanSee(project) {
		return false, TaskNotFound(id)
	}
	for _, perm := range perms {
		if w.Can(perm, project) {
			continue
		}
		if w.CanAuthor(perm, project) {
			author, err := tasks.AuthorID(ctx, id)
			if err != nil {
				return false, err
			}
			if author == w.UserID {
				own = true
				continue
			}
		}
		if !w.CanOwn(perm, project) {
			return false, ForbiddenTaskPerm(perm, id, project)
		}
		name, user, err := tasks.Assignee(ctx, id)
		if err != nil {
			return false, err
		}
		if user != w.UserID && !claims(ctx, w, perm, project, name) {
			return false, ForbiddenTaskPerm(perm, id, project)
		}
		own = true
	}
	return own, nil
}

// claims: the same request makes a free issue the writer's by the role's take, so take and start go together.
// Never for take itself: nobody gets an issue by the right that having it would give.
func claims(ctx context.Context, w *Principal, perm, project, cur string) bool {
	claim := claimOf(ctx)
	if claim == nil || perm == PermTake || !w.Can(PermTake, project) {
		return false
	}
	to := AssigneeValue(ctx, *claim)
	return to == w.Author && to != cur && (cur == "" || w.Can(PermAssign, project))
}

type claimKey struct{}

// claiming marks the assignee the checked request sets.
func claiming(ctx context.Context, assignee *string) context.Context {
	return context.WithValue(ctx, claimKey{}, assignee)
}

func claimOf(ctx context.Context) *string {
	v, _ := ctx.Value(claimKey{}).(*string)
	return v
}

type guardsKey struct{}

type guards struct {
	list []func(context.Context, TaskProjects) error
}

// Guarded collects the checks that rest on an assignee, for the write to repeat inside its transaction.
func Guarded(ctx context.Context) context.Context {
	if g, _ := ctx.Value(guardsKey{}).(*guards); g != nil {
		return ctx
	}
	return context.WithValue(ctx, guardsKey{}, &guards{})
}

func guard(ctx context.Context, check func(context.Context, TaskProjects) error) {
	if g, _ := ctx.Value(guardsKey{}).(*guards); g != nil {
		g.list = append(g.list, check)
	}
}

// RunGuards is for the store, first thing in a write transaction.
func RunGuards(ctx context.Context, tx TaskProjects) error {
	g, _ := ctx.Value(guardsKey{}).(*guards)
	if g == nil {
		return nil
	}
	replay := context.WithValue(ctx, guardsKey{}, (*guards)(nil))
	for _, check := range g.list {
		if err := check(replay, tx); err != nil {
			return err
		}
	}
	return nil
}

// CheckLink: edit on both ends. The assignee's own edit on dependent (the child, the blocked one, the duplicate) needs
// only comment on the other end; the reverse would change somebody else's issue. mutual: either end may be the own one.
func CheckLink(ctx context.Context, tasks TaskProjects, rights ProjectRights, dependent, other int64, mutual bool) error {
	own, err := checkLink(ctx, tasks, rights, dependent, other, mutual)
	if own && err == nil {
		guard(ctx, func(ctx context.Context, tx TaskProjects) error {
			return CheckLink(ctx, tx, rights, dependent, other, mutual)
		})
	}
	return err
}

func checkLink(ctx context.Context, tasks TaskProjects, rights ProjectRights, dependent, other int64, mutual bool) (bool, error) {
	ownD, errD := checkTask(ctx, tasks, rights, dependent, PermEdit)
	ownO, errO := checkTask(ctx, tasks, rights, other, PermEdit)
	switch {
	case errD == nil && errO == nil:
		return ownD || ownO, nil
	case errD == nil && ownD:
		if _, err := checkTask(ctx, tasks, rights, other, PermComment); err == nil {
			return true, nil
		}
	case mutual && errO == nil && ownO:
		if _, err := checkTask(ctx, tasks, rights, dependent, PermComment); err == nil {
			return true, nil
		}
	}
	if errD != nil {
		return false, errD
	}
	return false, errO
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
		if err := CheckTask(ctx, tasks, rights, task, perm); err != nil {
			return false, err
		}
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
