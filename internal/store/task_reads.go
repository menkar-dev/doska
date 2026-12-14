package store

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

// Чтения задач для самого хранилища и тестов: тонкие обёртки над репозиторием; адаптеры ходят через service.TaskService.

// Get — задача с вычисляемыми полями; невидимая отвечает как несуществующая.
func (s *Store) Get(ctx context.Context, id int64) (*Task, error) {
	return issue.LoadTask(ctx, s.taskRepo(), id, func(p string) bool { return canSee(ctx, p) })
}

func (s *Store) List(ctx context.Context, f Filter) ([]*Task, error) {
	return s.taskRepo().List(ctx, f)
}

func (s *Store) Assignees(ctx context.Context) ([]string, error) { return s.taskRepo().Assignees(ctx) }
