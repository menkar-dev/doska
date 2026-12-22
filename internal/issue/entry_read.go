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

// CheckEntryWrite — запись в задачу, к которой относится запись журнала.
func CheckEntryWrite(ctx context.Context, r EntryRepo, tasks TaskProjects, rights ProjectRights, id int64) error {
	if !rights.Scoped(ctx) {
		return nil
	}
	task, err := taskOfEntry(ctx, r, id)
	if err != nil {
		return err
	}
	if err := seeOwner(ctx, tasks, rights, task, id); err != nil {
		return err
	}
	return CheckTaskWrite(ctx, tasks, rights, task)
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
	if red != nil && e.Kind == "event" && len(red.RedactLog(ctx, []Entry{*e})) == 0 {
		return nil, nil, i18n.NotFound("err.nf.ref", id)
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
	q.Total = f.WithTotal && (!rights.Scoped(ctx) || rights.IsAdmin(ctx))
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
	if rights.Scoped(ctx) && !rights.IsAdmin(ctx) {
		es := make([]Entry, len(out))
		for i, a := range out {
			es[i] = a.Entry
		}
		kept := map[int64]bool{}
		for _, e := range red.RedactLog(ctx, es) {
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
