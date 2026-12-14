//go:build !prod

package store

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

// Уведомления и подписки для тестов хранилища: прод идёт через service.

type NotifyFilter = issue.NotifyFilter

// Notifications — входящее адресата и сколько непрочитанных.
func (s *Store) Notifications(ctx context.Context, f NotifyFilter) ([]*Notification, int, error) {
	p, err := issue.ReadNotifications(ctx, s.NotificationRepo(), feedRights{}, s, f)
	if err != nil {
		return nil, 0, err
	}
	return p.Items, p.Unread, nil
}

func (s *Store) Unread(ctx context.Context, who string) (int, error) {
	return issue.UnreadCount(ctx, s.NotificationRepo(), who)
}

func (s *Store) Watchers(ctx context.Context, task int64) ([]Watcher, error) {
	return issue.TaskWatchers(ctx, s.NotificationRepo(), s.taskRepo(), taskRights{}, task)
}

func (s *Store) MarkRead(ctx context.Context, who string, ids []int64, all bool) (int, error) {
	return issue.MarkRead(ctx, s.NotificationRepo(), s.NotificationUnits(), who, ids, all)
}

func (s *Store) Watch(ctx context.Context, task int64, who string, on bool) ([]Watcher, error) {
	if err := s.canWriteTask(ctx, task); err != nil {
		return nil, err
	}
	return issue.Watch(ctx, s.NotificationUnits(), task, who, on)
}

func (s *Store) PruneNotifications(ctx context.Context, days int) (int, error) {
	return issue.PruneNotifications(ctx, s.NotificationUnits(), days)
}
