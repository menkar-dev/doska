package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/jql"
)

func (s *Service) ApplyCommand(ctx context.Context, in jql.CommandInput) (*jql.CommandResult, error) {
	return jql.ApplyCommand(ctx, s.st, in, s.BulkEdit)
}
