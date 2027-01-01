package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

// A hidden one answers like a missing one.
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

// An issue number in the refusal would reveal that the entry exists and which issue it belongs to.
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

// 404 if hidden, 403 without the permission.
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

// own: the answer depends on who the assignee or author is.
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

// The same request takes a free issue by the role's take, so take and start go together.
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

// Collects the assignee-based checks for the write to repeat inside its transaction.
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

// For the store, first thing in a write transaction.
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

// Edit on both ends. The assignee's own edit on dependent (child, blocked, duplicate) needs only comment on
// the other end; the reverse would change another's issue. mutual: either end may be the own one.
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

// Own entry needs comment; another's needs delete and only the UI does it. Returns anyAuthor.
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

// An entry of a hidden issue answers like a missing one.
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

// Administrators are not checked and the entry is not looked up: "not found" stays with the domain.
func checked(ctx context.Context, rights ProjectRights) *Principal {
	if w := rights.Writer(ctx); w != nil && !w.Admin {
		return w
	}
	return nil
}
