package store

import (
	"context"
	"database/sql"

	"github.com/menkar-dev/doska/internal/issue"
)

type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type (
	WorkflowInput        = issue.WorkflowInput
	ProjectWorkflowInput = issue.ProjectWorkflowInput
	Move                 = issue.Move
	LabelsError          = issue.LabelsError
	ConfirmError         = issue.ConfirmError
)

// Для тестов: после переезда карточек, до записи процесса.
var migrationHook func(step string) error
