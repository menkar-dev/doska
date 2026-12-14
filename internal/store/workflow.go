package store

// Проекты, метки, журнал настроек. Хранение процессов — workflow_repo.go, правила над ними — internal/issue.

import (
	"context"
	"database/sql"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// ctxQuerier — *sql.DB или *sql.Tx.
type ctxQuerier interface {
	Querier
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Querier — общее у *sql.DB и *sql.Tx для чтения.
type Querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

type Project struct {
	Key        string `json:"key"`
	Prefix     string `json:"prefix"` // префикс ключей задач: TSK → TSK-12
	Name       string `json:"name"`
	Color      string `json:"color"`
	WorkflowID int64  `json:"workflow_id"`
	Workflow   string `json:"workflow"`
	Archived   bool   `json:"archived"`
	ArchivedAt string `json:"archived_at,omitempty"`
	Open       int    `json:"open_tasks"`
	Total      int    `json:"tasks"`
}

func (s *Store) Projects(ctx context.Context, includeArchived bool) ([]*Project, error) {
	q := `SELECT p.key, COALESCE(p.prefix, ''), p.name, p.color, p.workflow_id, w.name, p.archived_at,
			(SELECT COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id
				WHERE t.project = p.key AND st.category NOT IN ('done', 'cancelled')),
			(SELECT COUNT(*) FROM tasks t WHERE t.project = p.key)
		FROM projects p JOIN workflows w ON w.id = p.workflow_id`
	if !includeArchived {
		q += ` WHERE p.archived_at IS NULL`
	}
	q += ` ORDER BY p.archived_at IS NOT NULL, p.key`
	rows, err := s.DB.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Project{}
	for rows.Next() {
		var p Project
		var arch sql.NullString
		if err := rows.Scan(&p.Key, &p.Prefix, &p.Name, &p.Color, &p.WorkflowID, &p.Workflow, &arch, &p.Open, &p.Total); err != nil {
			return nil, err
		}
		p.Archived, p.ArchivedAt = arch.Valid, arch.String
		if canSee(ctx, p.Key) {
			out = append(out, &p)
		}
	}
	return out, rows.Err()
}

func (s *Store) Project(ctx context.Context, key string) (*Project, error) {
	all, err := s.Projects(ctx, true)
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		if p.Key == key {
			return p, nil
		}
	}
	return nil, i18n.NotFound("err.nf.project", key)
}

// audit пишет запись журнала настроек: ключ и аргументы, а в text — запасной текст на языке по умолчанию.
func (s *Store) audit(tx *sql.Tx, author, subject string, e i18n.M) error {
	_, err := tx.Exec(`INSERT INTO audit(at, author, subject, text, key, args) VALUES (?,?,?,?,?,?)`,
		s.Stamp(), authorOr(author), subject, evPlain(e), e.Key, marshalArgs(e.Args))
	return err
}

// Типы сценариев настроек живут в internal/issue; здесь — те же имена для адаптеров и тестов.
type (
	ProjectInput         = issue.ProjectInput
	WorkflowInput        = issue.WorkflowInput
	ProjectWorkflowInput = issue.ProjectWorkflowInput
	Move                 = issue.Move
	Plan                 = issue.WorkflowPlan
	LabelsError          = issue.LabelsError
	LabelInput           = issue.LabelInput
	// ConfirmError — действие требует подтверждения.
	ConfirmError = issue.ConfirmError
)

// refsTx — короткие ссылки на задачи по условию над t (tasks) и st (task_state).
func refsTx(q Querier, where string, args ...any) ([]Ref, error) {
	rows, err := q.Query(`SELECT t.id, t.type, t.seq, st.project_prefix, t.title, t.status, st.label, st.category, st.color, t.priority, t.points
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

// StatusCounts — карточек в каждом статусе процесса wid: archived=false — в живых проектах,
// true — в архивных.
func StatusCounts(q Querier, wid int64, archived bool) (map[string]int, error) {
	rows, err := q.Query(`SELECT t.status, COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id
		WHERE st.workflow_id = ? AND st.project_archived = ? GROUP BY t.status`, wid, archived)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

// WorkflowRepo — хранение процессов для сервисного слоя.
func (s *Store) WorkflowRepo() issue.WorkflowRepo { return workflowRepo{s.DB} }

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
	return labelsQ(s.DB)
}

func labelsQ(q Querier) ([]*Label, error) {
	rows, err := q.Query(`SELECT l.key, l.name, l.color, l.description, (SELECT COUNT(*) FROM task_tags g WHERE g.tag = l.key)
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
