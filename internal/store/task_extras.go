package store

import (
	"context"
	"database/sql"
)

// TaskExtras — журнал, работы, вложения и наблюдатели карточки: их домены ещё в хранилище, сервис собирает карточку из них.
type TaskExtras struct {
	Log         []Entry
	Worklog     []*Worklog
	Attachments []*Attachment
	Watchers    []Watcher
}

// Extras — то, что лежит в карточке сверх задачи и связей; журнал без записей чужих проектов.
func (s *Store) Extras(ctx context.Context, id int64) (*TaskExtras, error) {
	d := &TaskExtras{Log: []Entry{}}
	var err error
	if d.Worklog, err = s.scanWorklogs(ctx, s.DB, `task_id = ?`, id); err != nil {
		return nil, err
	}
	if d.Attachments, err = scanAttachments(ctx, s.DB, `task_id = ?`, id); err != nil {
		return nil, err
	}
	if d.Watchers, err = watchersOf(ctx, s.DB, id); err != nil {
		return nil, err
	}
	rd := s.renderer(ctx)
	rows, err := s.DB.QueryContext(ctx, `SELECT id, kind, author, text, at, edited_at, deleted_at, deleted_by, key, args FROM entries WHERE task_id = ? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	var touched []int
	for rows.Next() {
		var e Entry
		var edited, deleted, by, key, args sql.NullString
		if err := rows.Scan(&e.ID, &e.Kind, &e.Author, &e.Text, &e.At, &edited, &deleted, &by, &key, &args); err != nil {
			rows.Close()
			return nil, err
		}
		rd.fill(&e, key, args)
		e.EditedAt, e.DeletedAt, e.DeletedBy = edited.String, deleted.String, by.String
		if e.EditedAt != "" || e.DeletedAt != "" {
			touched = append(touched, len(d.Log))
		}
		d.Log = append(d.Log, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, i := range touched {
		if d.Log[i].History, err = revisionsOf(ctx, s.DB, d.Log[i].ID); err != nil {
			return nil, err
		}
		d.Log[i].Revisions = len(d.Log[i].History)
	}
	d.Log = s.RedactLog(ctx, d.Log)
	return d, nil
}
