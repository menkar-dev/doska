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

// refsTx — короткие ссылки на задачи по условию над t (tasks) и st (task_state).
func refsTx(ctx context.Context, q Querier, where string, args ...any) ([]Ref, error) {
	rows, err := q.QueryContext(ctx, `SELECT t.id, t.type, t.seq, st.project_prefix, t.title, t.status, st.label, st.category, st.color, t.priority, t.points
		FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE `+where+` ORDER BY t.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Ref{}
	for rows.Next() {
		var r Ref
		var pts, seq sql.NullInt64
		var prefix string
		if err := rows.Scan(&r.ID, &r.Type, &seq, &prefix, &r.Title, &r.Status, &r.StatusLabel, &r.Category, &r.StatusColor, &r.Priority, &pts); err != nil {
			return nil, err
		}
		if seq.Valid {
			r.Key = taskKey(prefix, &seq.Int64)
		}
		if pts.Valid {
			p := int(pts.Int64)
			r.Points = &p
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// migrationHook — точка отказа для тестов: вызывается посреди применения, после переезда карточек, до записи процесса.
var migrationHook func(step string) error
