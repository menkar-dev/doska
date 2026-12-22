package store

import "context"

// TaskExtras — журнал, вложения и наблюдатели карточки: их домены ещё в хранилище, сервис собирает карточку из них.
type TaskExtras struct {
	Log         []Entry
	Attachments []*Attachment
	Watchers    []Watcher
}

// Extras — то, что лежит в карточке сверх задачи и связей; журнал без записей чужих проектов.
func (s *Store) Extras(ctx context.Context, id int64) (*TaskExtras, error) {
	d := &TaskExtras{}
	var err error
	if d.Attachments, err = (attachmentRepo{s.DB}).TaskAttachments(ctx, id); err != nil {
		return nil, err
	}
	if d.Watchers, err = (notificationRepo{s.DB}).Watchers(ctx, id, Owner()); err != nil {
		return nil, err
	}
	if d.Log, err = s.EntryRepo().TaskEntries(ctx, id); err != nil {
		return nil, err
	}
	if d.Log, err = s.RedactLog(ctx, d.Log); err != nil {
		return nil, err
	}
	return d, nil
}
