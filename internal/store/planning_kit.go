//go:build testkit

package store

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

// Сценарии спринта и ранга для тестов хранилища: прод идёт через service.

func (s *Store) CreateSprint(ctx context.Context, in SprintInput) (*Sprint, error) {
	id, err := issue.CreateSprint(ctx, s.SprintRepo(), in)
	if err != nil {
		return nil, err
	}
	return s.Sprint(ctx, id)
}

func (s *Store) UpdateSprint(ctx context.Context, id int64, in SprintInput) (*Sprint, error) {
	if err := issue.UpdateSprint(ctx, s.SprintRepo(), id, in); err != nil {
		return nil, err
	}
	return s.Sprint(ctx, id)
}

func (s *Store) StartSprint(ctx context.Context, id int64, in SprintInput) (*Sprint, error) {
	if err := issue.StartSprint(ctx, s.SprintRepo(), id, in); err != nil {
		return nil, err
	}
	return s.Sprint(ctx, id)
}

func (s *Store) CompleteSprint(ctx context.Context, id int64, in CompleteInput) (*CompleteResult, error) {
	res, err := issue.CompleteSprint(ctx, s.SprintRepo(), id, in)
	if err != nil {
		return nil, err
	}
	if res.Sprint, err = s.Sprint(ctx, id); err != nil {
		return nil, err
	}
	return res, nil
}

func (s *Store) DeleteSprint(ctx context.Context, id int64, confirm int, author string) error {
	return issue.DeleteSprint(ctx, s.SprintRepo(), id, confirm, author)
}

func (s *Store) Plan(ctx context.Context, sprintID int64, in PlanInput) (*PlanResult, error) {
	run, err := issue.Plan(ctx, s.Planning(), sprintID, in)
	if err != nil {
		return nil, err
	}
	return s.PlanReply(ctx, run, in.DryRun)
}

func (s *Store) Move(ctx context.Context, id, before, after int64, author string) (*Task, error) {
	if err := issue.MoveInBacklog(ctx, s.Issues(), id, before, after, author); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}
