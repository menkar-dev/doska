package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/jql"
)

// ApplyCommand разбирает команду и применяет её пакетной правкой.
func (s *Service) ApplyCommand(ctx context.Context, in jql.CommandInput) (*jql.CommandResult, error) {
	return jql.ApplyCommand(ctx, s.st, in, s.st.BulkEdit)
}
