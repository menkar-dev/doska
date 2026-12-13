package store

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

// PlanReply собирает ответ планирования: задачи «после» и итоги пакета, объём спринта и velocity.
func (s *Store) PlanReply(ctx context.Context, run *issue.PlanRun, dry bool) (*PlanResult, error) {
	res, err := s.Batched(ctx, run.IDs, dry, run.Out)
	if err != nil {
		return nil, err
	}
	after, velocity, err := run.Summary(ctx, s.Planning())
	if err != nil {
		return nil, err
	}
	return &PlanResult{Sprint: run.Sprint, DryRun: dry, Count: res.Count, Tasks: res.Tasks, Failures: []BulkFailure{},
		Warnings: res.Warnings, After: after, Velocity: velocity}, nil
}
