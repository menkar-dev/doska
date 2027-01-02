//go:build !prod

package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

type taskRights struct{}

func (taskRights) Scoped(ctx context.Context) bool { return issue.WriterOf(ctx) != nil }

func (taskRights) CanSee(ctx context.Context, project string) bool { return canSee(ctx, project) }

func (taskRights) Writer(ctx context.Context) *issue.Principal { return issue.WriterOf(ctx) }

func (s *Store) canWriteTask(ctx context.Context, id int64) error {
	return issue.CheckTask(ctx, s.taskRepo(), taskRights{}, id, issue.PermEdit)
}

// table must be a literal from this file.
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
	// an entry of an invisible task answers as a missing entry, without the task number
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
