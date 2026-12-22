package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

// NotificationService — входящее и подписки: права записи в задачу, видимость, граница транзакции, DTO наружу.
// Правила (адресат, предел, прочтение, кто подписывается) — в issue; строки пишет notificationTx.
type NotificationService struct {
	repo  issue.NotificationRepo  // чтения вне транзакции
	units issue.NotificationUnits // граница транзакции записей
	tasks issue.TaskRepo          // проект задачи: от него права
	log   issue.LogRedactor       // скрытие событий о невидимых задачах
	acl   Access
}

func NewNotificationService(repo issue.NotificationRepo, units issue.NotificationUnits, tasks issue.TaskRepo, log issue.LogRedactor, acl Access) *NotificationService {
	return &NotificationService{repo: repo, units: units, tasks: tasks, log: log, acl: acl}
}

func (s *Service) Notifications() *NotificationService { return s.notifications }

// List — уведомления адресата, свежие сверху, и сколько непрочитанных; по личному токену — только свои.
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

// Unread — сколько непрочитанных у адресата (значок в шапке); пустой — владелец, по личному токену — только свои.
func (s *NotificationService) Unread(ctx context.Context, who string) (int, error) {
	who, err := ActorOf(ctx).TokenReader(who)
	if err != nil {
		return 0, err
	}
	return issue.UnreadCount(ctx, s.repo, who)
}

// MarkRead отмечает прочитанными свои уведомления: перечисленные или все.
func (s *NotificationService) MarkRead(ctx context.Context, who string, ids []int64, all bool) (int, error) {
	who, err := ActorOf(ctx).TokenAuthor(who)
	if err != nil {
		return 0, err
	}
	return issue.MarkRead(ctx, s.repo, s.units, who, ids, all)
}

// Watchers — кто следит за задачей; невидимая задача отвечает как несуществующая.
func (s *NotificationService) Watchers(ctx context.Context, task int64) ([]*WatcherDTO, error) {
	ws, err := issue.TaskWatchers(ctx, s.repo, s.tasks, s.acl, task)
	if err != nil {
		return nil, err
	}
	return watcherDTOs(ws), nil
}

// Watch подписывает себя на задачу или отписывает; нужна запись в задачу.
func (s *NotificationService) Watch(ctx context.Context, task int64, who string, on bool) ([]*WatcherDTO, error) {
	who, err := ActorOf(ctx).TokenAuthor(who)
	if err != nil {
		return nil, err
	}
	if err := issue.CheckTask(ctx, s.tasks, s.acl, task, issue.PermEdit); err != nil {
		return nil, err
	}
	ws, err := issue.Watch(ctx, s.units, task, who, on)
	if err != nil {
		return nil, err
	}
	return watcherDTOs(ws), nil
}

// Prune — уборка по сроку, раз в сутки.
func (s *NotificationService) Prune(ctx context.Context, days int) (int, error) {
	return issue.PruneNotifications(ctx, s.units, days)
}
