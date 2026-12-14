//go:build !prod

package store

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

// Чтения фильтров для тестов хранилища: прод идёт через service.FilterService.

type (
	SavedFilter = issue.SavedFilter
	FilterInput = issue.FilterInput
)

func (s *Store) Filters(ctx context.Context) ([]*SavedFilter, error) {
	return s.FilterRepo().Filters(ctx)
}

// FilterByRef — фильтр по номеру или имени (без учёта регистра).
func (s *Store) FilterByRef(ctx context.Context, ref string) (*SavedFilter, error) {
	return issue.LoadFilter(ctx, s.FilterRepo(), ref)
}
