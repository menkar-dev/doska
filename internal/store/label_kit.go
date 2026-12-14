//go:build !prod

package store

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

// Типы, чтения и записи меток для тестов хранилища: прод идёт через service.LabelService, права проверяет он;
// здесь тот же отказ.
type (
	Label      = issue.Label
	LabelInput = issue.LabelInput
)

func (s *Store) Labels(ctx context.Context) ([]*Label, error) { return s.LabelRepo().Labels(ctx) }

func (s *Store) Label(ctx context.Context, key string) (*Label, error) {
	return issue.LoadLabel(ctx, s.LabelRepo(), key)
}

func (s *Store) CreateLabel(ctx context.Context, in LabelInput) (*Label, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	key, err := issue.CreateLabel(ctx, s.AdminRepo(), in)
	if err != nil {
		return nil, err
	}
	return s.Label(ctx, key)
}

func (s *Store) UpdateLabel(ctx context.Context, key string, in LabelInput) (*Label, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	if err := issue.UpdateLabel(ctx, s.AdminRepo(), key, in); err != nil {
		return nil, err
	}
	return s.Label(ctx, key)
}

// MergeLabel — слияние; второй результат — сколько задач архивных проектов оно не тронуло.
func (s *Store) MergeLabel(ctx context.Context, from, into, author string) (*MergedLabel, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	skipped, err := issue.MergeLabel(ctx, s.AdminRepo(), from, into, author)
	if err != nil {
		return nil, err
	}
	l, err := s.Label(ctx, into)
	if err != nil {
		return nil, err
	}
	return &MergedLabel{Label: l, Skipped: skipped}, nil
}

// MergedLabel — метка после слияния и число нетронутых задач архивных проектов.
type MergedLabel struct {
	*Label
	Skipped int
}

func (s *Store) DeleteLabel(ctx context.Context, key string, confirm int, author string) (int, error) {
	if err := RequireAdmin(ctx); err != nil {
		return 0, err
	}
	return issue.DeleteLabel(ctx, s.AdminRepo(), key, confirm, author)
}
