//go:build !prod

package store

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

// Сценарии спринта и ранга для тестов хранилища: прод идёт через service.

func (s *Store) CreateSprint(ctx context.Context, in SprintInput) (*Sprint, error) {
	if err := issue.RequireAdmin(IsAdmin(ctx)); err != nil {
		return nil, err
	}
	id, _, err := issue.CreateSprint(ctx, s.SprintUnits(), in)
	if err != nil {
		return nil, err
	}
	return s.Sprint(ctx, id)
}

func (s *Store) UpdateSprint(ctx context.Context, id int64, in SprintInput) (*Sprint, error) {
	if err := issue.RequireAdmin(IsAdmin(ctx)); err != nil {
		return nil, err
	}
	if err := issue.UpdateSprint(ctx, s.SprintUnits(), id, in); err != nil {
		return nil, err
	}
	return s.Sprint(ctx, id)
}

func (s *Store) StartSprint(ctx context.Context, id int64, in SprintInput) (*Sprint, error) {
	if err := issue.RequireAdmin(IsAdmin(ctx)); err != nil {
		return nil, err
	}
	if err := issue.StartSprint(ctx, s.SprintUnits(), id, in); err != nil {
		return nil, err
	}
	return s.Sprint(ctx, id)
}

func (s *Store) CompleteSprint(ctx context.Context, id int64, in CompleteInput) (*CompleteResult, error) {
	if err := issue.RequireAdmin(IsAdmin(ctx)); err != nil {
		return nil, err
	}
	res, err := issue.CompleteSprint(ctx, s.SprintUnits(), id, in)
	if err != nil {
		return nil, err
	}
	sp, err := s.Sprint(ctx, id)
	if err != nil {
		return nil, err
	}
	return &CompleteResult{CompleteResult: *res, Sprint: sp}, nil
}

func (s *Store) DeleteSprint(ctx context.Context, id int64, confirm int, author string) error {
	if err := issue.RequireAdmin(IsAdmin(ctx)); err != nil {
		return err
	}
	return issue.DeleteSprint(ctx, s.SprintUnits(), id, confirm, author)
}

func (s *Store) Plan(ctx context.Context, sprintID int64, in PlanInput) (*PlanResult, error) {
	run, err := issue.Plan(ctx, kitPlan{s.kitRepo(), s.PlanReads()}, s.SprintRepo(), sprintID, in)
	if err != nil {
		return nil, err
	}
	res, err := s.Batched(ctx, run.IDs, in.DryRun, run.Out)
	if err != nil {
		return nil, err
	}
	after, velocity, err := run.Summary(ctx, kitPlan{s.kitRepo(), s.PlanReads()})
	if err != nil {
		return nil, err
	}
	run.Sprint.MarkDaysLeft(s.Today())
	return &PlanResult{Sprint: run.Sprint, DryRun: in.DryRun, Count: res.Count, Tasks: res.Tasks, Failures: []BulkFailure{},
		Warnings: res.Warnings, After: after, Velocity: velocity}, nil
}

func (s *Store) Move(ctx context.Context, id, before, after int64, author string) (*Task, error) {
	if err := issue.MoveInBacklog(ctx, s.kitRepo(), id, before, after, author); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

// kitPlan — порт планирования для тестов хранилища: пакет правок с правами плюс чтения.
type kitPlan struct {
	issue.Repo
	issue.PlanReads
}
