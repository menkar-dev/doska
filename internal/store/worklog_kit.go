//go:build !prod

package store

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

func PtrF(v float64) *float64 { return &v }

// Учёт времени для тестов хранилища: права, как у сервиса, проверяют запросы доступа хранилища; прод идёт через
// service.WorklogService.

func (s *Store) LogWork(ctx context.Context, id int64, in LogWorkInput) (*Worklog, error) {
	if err := s.canWriteTask(ctx, id); err != nil {
		return nil, err
	}
	wid, err := issue.LogWork(ctx, s.WorklogUnits(), id, in, s.Today())
	if err != nil {
		return nil, err
	}
	return s.Worklog(ctx, wid)
}

func (s *Store) DeleteWorklog(ctx context.Context, wid int64, author string, anyAuthor bool) error {
	if err := s.writeVia(ctx, "worklogs", wid); err != nil {
		return err
	}
	return issue.DeleteWorklog(ctx, s.WorklogUnits(), wid, author, anyAuthor)
}

// Worklog — запись журнала работ.
func (s *Store) Worklog(ctx context.Context, id int64) (*Worklog, error) {
	if err := s.seeVia(ctx, "worklogs", id); err != nil {
		return nil, err
	}
	w, found, err := s.WorklogRepo().Worklog(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, i18n.NotFound("err.nf.worklog", id)
	}
	return w, nil
}

// Worklogs — журнал работ задачи, свежие сверху.
func (s *Store) Worklogs(ctx context.Context, id int64) ([]*Worklog, error) {
	if err := s.CanSeeTask(ctx, id); err != nil {
		return nil, err
	}
	if _, err := getTx(ctx, s.DB, id); err != nil {
		return nil, err
	}
	return s.WorklogRepo().TaskWorklogs(ctx, id)
}
