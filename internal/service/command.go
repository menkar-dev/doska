package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/jql"
)

func (s *Service) ApplyCommand(ctx context.Context, in jql.CommandInput) (*jql.CommandResult, error) {
	return jql.ApplyCommand(ctx, s.st, in, s.BulkEdit)
}

// CommandResultDTO — итог команды: пакет и разобранные шаги.
type CommandResultDTO struct {
	*BulkResultDTO
	Steps []jql.CommandStep `json:"steps"`
}

// NewCommandResultDTO — итог команды в JSON-форму.
func NewCommandResultDTO(r *jql.CommandResult) *CommandResultDTO {
	if r == nil {
		return nil
	}
	return &CommandResultDTO{BulkResultDTO: NewBulkResultDTO(r.BulkResult), Steps: r.Steps}
}
