package store

// Метки, журнал настроек. Хранение процессов — workflow_repo.go, правила над ними — internal/issue.

import (
	"context"
	"database/sql"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Querier — общее у *sql.DB и *sql.Tx для чтения.
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// audit пишет запись журнала настроек: ключ и аргументы, а в text — запасной текст на языке по умолчанию.
func (s *Store) audit(ctx context.Context, tx *sql.Tx, author, subject string, e i18n.M) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO audit(at, author, subject, text, key, args) VALUES (?,?,?,?,?,?)`,
		s.Stamp(), authorOr(author), subject, evPlain(e), e.Key, marshalArgs(e.Args))
	return err
}

// Типы сценариев настроек живут в internal/issue; здесь — те же имена для адаптеров и тестов.
type (
	WorkflowInput        = issue.WorkflowInput
	ProjectWorkflowInput = issue.ProjectWorkflowInput
	Move                 = issue.Move
	LabelsError          = issue.LabelsError
	LabelInput           = issue.LabelInput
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

// AuditEntry — запись журнала настроек.
type AuditEntry struct {
	ID      int64  `json:"-"`
	At      string `json:"at"`
	Author  string `json:"author"`
	Subject string `json:"subject"`
	Text    string `json:"text"`
}

func (s *Store) Audit(ctx context.Context, limit int) ([]AuditEntry, error) {
	if limit <= 0 {
		limit = 50
	}
	es, _, err := s.AuditPage(ctx, 0, false, limit, nil)
	return es, err
}

// AuditPage — keyset по id (читать журнал настроек вправе администратор: проверка — в service): after — id последней выданной записи (0 — с начала), asc — от старых;
// второй результат — есть ли ещё. total, если задан, получает число записей.
func (s *Store) AuditPage(ctx context.Context, after int64, asc bool, limit int, total *int) ([]AuditEntry, bool, error) {
	if total != nil {
		if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit`).Scan(total); err != nil {
			return nil, false, err
		}
	}
	op, order := "<", "DESC"
	if asc {
		op, order = ">", "ASC"
	}
	rd := s.renderer(ctx)
	rows, err := s.DB.QueryContext(ctx, `SELECT id, at, author, subject, text, key, args FROM audit WHERE (? = 0 OR id `+op+` ?) ORDER BY id `+order+` LIMIT ?`, after, after, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var key, args sql.NullString
		if err := rows.Scan(&e.ID, &e.At, &e.Author, &e.Subject, &e.Text, &key, &args); err != nil {
			return nil, false, err
		}
		e.Text = rd.text(key.String, args.String, e.Text)
		out = append(out, e)
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, rows.Err()
}

type Label struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description,omitempty"`
	Usage       int    `json:"usage"`
	// Skipped — после слияния: задачи архивных проектов, которых оно не коснулось.
	Skipped int `json:"skipped_archived,omitempty"`
}

func (s *Store) Labels(ctx context.Context) ([]*Label, error) {
	return labelsQ(ctx, s.DB)
}

func labelsQ(ctx context.Context, q Querier) ([]*Label, error) {
	rows, err := q.QueryContext(ctx, `SELECT l.key, l.name, l.color, l.description, (SELECT COUNT(*) FROM task_tags g WHERE g.tag = l.key)
		FROM labels l ORDER BY l.key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Label{}
	for rows.Next() {
		var l Label
		if err := rows.Scan(&l.Key, &l.Name, &l.Color, &l.Description, &l.Usage); err != nil {
			return nil, err
		}
		out = append(out, &l)
	}
	return out, rows.Err()
}

// Label — метка справочника по ключу.
func (s *Store) Label(ctx context.Context, key string) (*Label, error) {
	all, err := s.Labels(ctx)
	if err != nil {
		return nil, err
	}
	for _, l := range all {
		if l.Key == key {
			return l, nil
		}
	}
	return nil, i18n.NotFound("err.nf.label", key)
}
