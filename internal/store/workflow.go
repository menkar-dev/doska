package store

// Общее хранилище настроек. Хранение процессов — workflow_repo.go, правила над ними — internal/issue.

import (
	"context"
	"database/sql"

	"github.com/menkar-dev/doska/internal/issue"
)

// Querier — общее у *sql.DB и *sql.Tx для чтения.
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Типы сценариев настроек живут в internal/issue; здесь — те же имена для адаптеров и тестов.
type (
	WorkflowInput        = issue.WorkflowInput
	ProjectWorkflowInput = issue.ProjectWorkflowInput
	Move                 = issue.Move
	LabelsError          = issue.LabelsError
	// ConfirmError — действие требует подтверждения.
	ConfirmError = issue.ConfirmError
)

// migrationHook — точка отказа для тестов: вызывается посреди применения, после переезда карточек, до записи процесса.
var migrationHook func(step string) error
