//go:build !prod

package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Права на задачу для тестовых помощников хранилища: прод проверяет их в service.

// taskRights — права по принципалу из контекста (порт ProjectRights) для тестовых помощников.
type taskRights struct{}

func (taskRights) Scoped(ctx context.Context) bool { return issue.WriterOf(ctx) != nil }

func (taskRights) CanSee(ctx context.Context, project string) bool { return canSee(ctx, project) }

func (taskRights) Writer(ctx context.Context) *issue.Principal { return issue.WriterOf(ctx) }

// canWriteTask — правка задачи: невидимая 404, без права edit 403.
func (s *Store) canWriteTask(ctx context.Context, id int64) error {
	return issue.CheckTask(ctx, s.taskRepo(), taskRights{}, id, issue.PermEdit)
}

// taskVia — задача, к которой относится запись, вложение или списание; ErrNotFound, если нет.
// table — только литералы из этого файла.
func (s *Store) taskVia(ctx context.Context, table string, id int64) (int64, error) {
	var tid int64
	if err := s.DB.QueryRowContext(ctx, `SELECT task_id FROM `+table+` WHERE id = ?`, id).Scan(&tid); err != nil {
		if err == sql.ErrNoRows {
			return 0, i18n.NotFound("err.nf.ref", id)
		}
		return 0, err
	}
	return tid, nil
}

func (s *Store) seeVia(ctx context.Context, table string, id int64) error {
	if issue.WriterOf(ctx) == nil {
		return nil
	}
	tid, err := s.taskVia(ctx, table, id)
	if err != nil {
		return err
	}
	// запись невидимой задачи — как несуществующая запись, без номера задачи
	if err := s.CanSeeTask(ctx, tid); errors.Is(err, i18n.ErrNotFound) {
		return i18n.NotFound("err.nf.ref", id)
	} else if err != nil {
		return err
	}
	return nil
}

func (s *Store) writeVia(ctx context.Context, table string, id int64) error {
	if issue.WriterOf(ctx) == nil {
		return nil
	}
	tid, err := s.taskVia(ctx, table, id)
	if err != nil {
		return err
	}
	return s.canWriteTask(ctx, tid)
}
