package issue

import (
	"context"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Правила чтения журнала и комментариев: запись видна и доступна по проекту её задачи; лента — по видимым проектам.

// LoadEntry — запись журнала; нет такой — отказ по номеру записи.
func LoadEntry(ctx context.Context, r EntryRepo, id int64) (*Entry, error) {
	e, found, err := r.Entry(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, i18n.NotFound("err.nf.log_entry", id)
	}
	return e, nil
}

// EntryWithRevisions — запись с числом ревизий: так её видит вызывающий после правки.
func EntryWithRevisions(ctx context.Context, r EntryRepo, id int64) (*Entry, error) {
	e, err := LoadEntry(ctx, r, id)
	if err != nil {
		return nil, err
	}
	e.Revisions, err = r.RevisionCount(ctx, id)
	return e, err
}

// taskOfEntry — задача записи; нет такой записи — отказ по номеру.
func taskOfEntry(ctx context.Context, r EntryRepo, id int64) (int64, error) {
	e, found, err := r.Entry(ctx, id)
	if err != nil {
		return 0, err
	}
	if !found {
		return 0, i18n.NotFound("err.nf.ref", id)
	}
	return e.Task, nil
}

// CheckEntryWrite — правка (del == false) или удаление комментария: правила checkItem.
func CheckEntryWrite(ctx context.Context, r EntryRepo, tasks TaskProjects, rights ProjectRights, id int64, author string, del, ui bool) (bool, error) {
	if checked(ctx, rights) == nil {
		return ui, nil
	}
	e, found, err := r.Entry(ctx, id)
	if err != nil {
		return false, err
	}
	if !found {
		return false, i18n.NotFound("err.nf.ref", id)
	}
	return checkItem(ctx, tasks, rights, e.Task, id, e.Author, author, del, ui)
}

// CheckEntryAdmin — запись, доступная по праву perm проекта задачи комментария (стирание истории).
func CheckEntryAdmin(ctx context.Context, r EntryRepo, tasks TaskProjects, rights ProjectRights, id int64, perm string) error {
	w := checked(ctx, rights)
	if w == nil {
		return nil
	}
	task, err := taskOfEntry(ctx, r, id)
	if err != nil {
		return err
	}
	project, found, err := tasks.ProjectOf(ctx, task)
	if err != nil {
		return err
	}
	if !found || !w.CanSee(project) {
		return i18n.NotFound("err.nf.ref", id)
	}
	if !w.Can(perm, project) {
		return ForbiddenTaskPerm(perm, task, project)
	}
	return nil
}

// CommentHistory — комментарий и его прежние тексты, старые первыми; запись невидимой задачи отвечает как несуществующая.
func CommentHistory(ctx context.Context, r EntryRepo, tasks TaskProjects, rights ProjectRights, red LogRedactor, id int64) (*Entry, []Revision, error) {
	if rights.Scoped(ctx) {
		task, err := taskOfEntry(ctx, r, id)
		if err != nil {
			return nil, nil, err
		}
		if err := seeOwner(ctx, tasks, rights, task, id); err != nil {
			return nil, nil, err
		}
	}
	e, err := LoadEntry(ctx, r, id)
	if err != nil {
		return nil, nil, err
	}
	// событие видимой задачи, назвавшее невидимую (связь, перенос), скрыто так же, как в журнале
	if red != nil && e.Kind == "event" {
		vis, err := red.RedactLog(ctx, []Entry{*e})
		if err != nil {
			return nil, nil, err
		}
		if len(vis) == 0 {
			return nil, nil, i18n.NotFound("err.nf.ref", id)
		}
	}
	revs, err := r.Revisions(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	e.Revisions = len(revs)
	return e, revs, nil
}

// ReadActivity — журнал задач проекта (или всех), свежее сверху. Архивный проект — только если назван явно.
// Текст удалённых комментариев не показывается; события с названной невидимой задачей читающему не отдаются.
func ReadActivity(ctx context.Context, r EntryRepo, projects ProjectRepo, rights ActivityRights, red LogRedactor, f ActivityFilter) (*ActivityPage, error) {
	lim := f.Limit
	if !f.Page && (lim <= 0 || lim > ActivityMax) {
		lim = 50
	}
	if f.Project != "" {
		if err := RequireProject(ctx, projects, f.Project, func(p string) bool { return rights.CanSee(ctx, p) }); err != nil {
			return nil, err
		}
	}
	q := FeedQuery{Project: f.Project, Kind: f.Kind}
	if a := strings.TrimSpace(f.Author); a != "" {
		q.Author = NormAssignee(a)
	}
	switch f.Kind {
	case "", "comment", "event":
	default:
		return nil, i18n.Invalid("err.comment.kind", f.Kind)
	}
	q.After, q.Before, q.Asc, q.Limit = f.After, f.Before, f.Asc, lim+1
	q.Total = f.WithTotal && rights.SeesAll(ctx)
	out, total, err := r.Feed(ctx, q)
	if err != nil {
		return nil, err
	}
	page := &ActivityPage{Total: total}
	if page.More = len(out) > lim; page.More {
		out = out[:lim]
	}
	if len(out) > 0 {
		page.LastID = out[len(out)-1].ID
	}
	if !rights.SeesAll(ctx) {
		es := make([]Entry, len(out))
		for i, a := range out {
			es[i] = a.Entry
		}
		seen, err := red.RedactLog(ctx, es)
		if err != nil {
			return nil, err
		}
		kept := map[int64]bool{}
		for _, e := range seen {
			kept[e.ID] = true
		}
		vis := out[:0:0]
		for _, a := range out {
			if kept[a.ID] {
				vis = append(vis, a)
			}
		}
		out = vis
	}
	page.Items = out
	return page, nil
}
