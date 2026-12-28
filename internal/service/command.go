package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/jql"
)

func (s *Service) ApplyCommand(ctx context.Context, in jql.CommandInput) (*jql.CommandResult, error) {
	return s.suggest.ApplyCommand(ctx, in, s.tasks.bulk)
}

func (s *Service) Suggest() *jql.Suggester { return s.suggest }

type CommandResultDTO struct {
	*BulkResultDTO
	Steps []jql.CommandStep `json:"steps"`
}

func NewCommandResultDTO(r *jql.CommandResult) *CommandResultDTO {
	if r == nil {
		return nil
	}
	return &CommandResultDTO{BulkResultDTO: NewBulkResultDTO(r.BulkResult), Steps: r.Steps}
}
