package store

import "context"

type TaskExtras struct {
	Log         []Entry
	Attachments []*Attachment
	Watchers    []Watcher
}

// The journal leaves out entries of foreign projects.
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
