//go:build !prod

package store

import (
	"context"
	"strconv"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
)

// Типы и чтения спринтов для тестов хранилища: прод читает через service.SprintService.
type (
	Sprint        = issue.Sprint
	SprintInput   = issue.SprintInput
	CompleteInput = issue.CompleteInput
	PlanInput     = issue.PlanInput
	SprintLoad    = issue.SprintLoad
	BurnDay       = issue.BurnDay
	BurnPoint     = issue.BurnPoint
	HistMember    = issue.HistMember
)

// CompleteResult — итог завершения с перечитанным спринтом.
type CompleteResult struct {
	issue.CompleteResult
	Sprint *Sprint
}

// PlanResult — итог планирования: спринт до правки, объём после, velocity, затронутые задачи.
type PlanResult struct {
	Sprint   *Sprint
	Velocity float64
	After    SprintLoad
	DryRun   bool `json:"dry_run"`
	Count    int
	Tasks    []*Task
	Failures []BulkFailure
	Warnings []TaskWarnings
}

func (s *Store) Sprint(ctx context.Context, id int64) (*Sprint, error) {
	sp, err := issue.LoadSprint(ctx, s.SprintRepo(), id)
	if err == nil {
		sp.MarkDaysLeft(s.Today())
	}
	return sp, err
}

func (s *Store) Sprints(ctx context.Context, closed bool) ([]*Sprint, error) {
	ss, err := s.SprintRepo().Sprints(ctx, closed)
	for _, sp := range ss {
		sp.MarkDaysLeft(s.Today())
	}
	return ss, err
}

// ActiveSprint — идущий спринт доски или nil.
func (s *Store) ActiveSprint(ctx context.Context) (*Sprint, error) {
	sp, found, err := s.SprintRepo().ActiveSprint(ctx)
	if err != nil || !found {
		return nil, err
	}
	sp.MarkDaysLeft(s.Today())
	return sp, nil
}

func (s *Store) QuickSprint(ctx context.Context) (*Sprint, error) {
	open, err := s.Sprints(ctx, false)
	return issue.QuickSprint(open), err
}

func (s *Store) SprintRef(ctx context.Context, ref string) (int64, error) {
	return issue.SprintRef(ctx, s.SprintRepo(), ref)
}

// SprintTasks — задачи спринта по рангу, вместе с закрытыми.
func (s *Store) SprintTasks(ctx context.Context, id int64) ([]*Task, error) {
	return s.List(ctx, Filter{Sprint: strconv.FormatInt(id, 10), IncludeArchived: true, ArchivedProject: true, Sort: "rank"})
}

func (s *Store) Burndown(ctx context.Context, id int64) ([]BurnDay, error) {
	sp, err := issue.LoadSprint(ctx, s.SprintRepo(), id)
	if err != nil {
		return nil, err
	}
	if !issue.HasBurndown(sp, IsAdmin(ctx)) {
		return []BurnDay{}, nil
	}
	pts, err := s.SprintRepo().BurndownPoints(ctx, id)
	if err != nil {
		return nil, err
	}
	return issue.Burndown(sp, pts, s.Today()), nil
}

func MkSprint(t *testing.T, s *Store, project, name string, capacity int) *Sprint {
	t.Helper()
	sp, err := s.CreateSprint(context.Background(), SprintInput{Name: &name, Capacity: &capacity, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return sp
}

func ErrOnly(_ any, err error) error { return err }
