package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

// LinkService — связи задач: право записи в обе задачи, граница транзакции. Правила (виды, циклы, один родитель,
// типы, архив) — в issue; чтение связей задачи отдаёт TaskService.
type LinkService struct {
	units issue.LinkUnits    // граница транзакции записей
	tasks issue.TaskProjects // проект задачи: от него права
	acl   Access
}

func NewLinkService(units issue.LinkUnits, tasks issue.TaskProjects, acl Access) *LinkService {
	return &LinkService{units: units, tasks: tasks, acl: acl}
}

func (s *Service) Links() *LinkService { return s.links }

// checkWrite — запись в обе задачи; первая невидимая или read-only отклоняет всё.
func (s *LinkService) checkWrite(ctx context.Context, ids ...int64) error {
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if err := issue.CheckTask(ctx, s.tasks, s.acl, id, issue.PermEdit); err != nil {
			return err
		}
	}
	return nil
}

// Link ставит связь «from <type> to»; added == false — такая уже стояла.
func (s *LinkService) Link(ctx context.Context, from int64, in LinkInputDTO) (added bool, err error) {
	if err := s.checkWrite(ctx, from, in.To); err != nil {
		return false, err
	}
	return issue.Link(ctx, s.units, from, in.Type, in.To, in.Author)
}

// Unlink снимает связь; сняли последний открытый блокер открытой задачи — ей пишется об этом событие.
func (s *LinkService) Unlink(ctx context.Context, from int64, in LinkInputDTO) error {
	if err := s.checkWrite(ctx, from, in.To); err != nil {
		return err
	}
	return issue.Unlink(ctx, s.units, from, in.Type, in.To, in.Author)
}
