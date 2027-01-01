package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

type NotificationService struct {
	repo  issue.NotificationRepo
	units issue.NotificationUnits
	tasks issue.TaskRepo
	log   issue.LogRedactor
	acl   Access
}

func NewNotificationService(repo issue.NotificationRepo, units issue.NotificationUnits, tasks issue.TaskRepo, log issue.LogRedactor, acl Access) *NotificationService {
	return &NotificationService{repo: repo, units: units, tasks: tasks, log: log, acl: acl}
}

func (s *Service) Notifications() *NotificationService { return s.notifications }

// A personal token lists only its own.
func (s *NotificationService) List(ctx context.Context, f NotifyFilterDTO) (*NotificationPageDTO, error) {
	var err error
	if f.Who, err = ActorOf(ctx).TokenReader(f.Who); err != nil {
		return nil, err
	}
	p, err := issue.ReadNotifications(ctx, s.repo, s.acl, s.log, f.model())
	if err != nil {
		return nil, err
	}
	return notificationPageDTO(p), nil
}

// Empty who means owner; a personal token sees only its own.
func (s *NotificationService) Unread(ctx context.Context, who string) (int, error) {
	who, err := ActorOf(ctx).TokenReader(who)
	if err != nil {
		return 0, err
	}
	return issue.UnreadCount(ctx, s.repo, who)
}

func (s *NotificationService) MarkRead(ctx context.Context, who string, ids []int64, all bool) (int, error) {
	who, err := ActorOf(ctx).TokenAuthor(who)
	if err != nil {
		return 0, err
	}
	return issue.MarkRead(ctx, s.repo, s.units, who, ids, all)
}

func (s *NotificationService) Watchers(ctx context.Context, task int64) ([]*WatcherDTO, error) {
	ws, err := issue.TaskWatchers(ctx, s.repo, s.tasks, s.acl, task)
	if err != nil {
		return nil, err
	}
	return watcherDTOs(ws), nil
}

// Whoever sees the issue may watch it.
func (s *NotificationService) Watch(ctx context.Context, task int64, who string, on bool) ([]*WatcherDTO, error) {
	who, err := ActorOf(ctx).TokenAuthor(who)
	if err != nil {
		return nil, err
	}
	ctx = issue.Guarded(ctx)
	if err := issue.CheckTask(ctx, s.tasks, s.acl, task, issue.PermBrowse); err != nil {
		return nil, err
	}
	ws, err := issue.Watch(ctx, s.units, task, who, on)
	if err != nil {
		return nil, err
	}
	return watcherDTOs(ws), nil
}

func (s *NotificationService) Prune(ctx context.Context, days int) (int, error) {
	return issue.PruneNotifications(ctx, s.units, days)
}
