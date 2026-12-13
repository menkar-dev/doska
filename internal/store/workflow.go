package store

// Процессы (workflow), проекты и метки. Статус имеет неизменный ключ и категорию
// (backlog / active / waiting / done / cancelled); вся логика доски идёт по
// категории, а не по ключу. Задача без проекта живёт по процессу по умолчанию.

import (
	"context"
	"database/sql"
	"errors"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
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

func LoadWorkflow(q Querier, id int64) (*workflow.Workflow, error) {
	w := &workflow.Workflow{ID: id, Statuses: []workflow.WStatus{}, Transitions: []workflow.Transition{}, Projects: []string{}}
	var def bool
	err := q.QueryRow(`SELECT name, is_default, updated_at FROM workflows WHERE id = ?`, id).Scan(&w.Name, &def, &w.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, i18n.NotFound("err.nf.workflow", id)
	}
	if err != nil {
		return nil, err
	}
	w.Default = def
	rows, err := q.Query(`SELECT key, label, color, category, wip, waits_owner, queue FROM workflow_statuses WHERE workflow_id = ? ORDER BY pos`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var s workflow.WStatus
		var wip sql.NullInt64
		if err := rows.Scan(&s.Key, &s.Label, &s.Color, &s.Category, &wip, &s.WaitsOwner, &s.Queue); err != nil {
			rows.Close()
			return nil, err
		}
		if wip.Valid {
			v := int(wip.Int64)
			s.WIP = &v
		}
		w.Statuses = append(w.Statuses, s)
	}
	rows.Close()
	rows, err = q.Query(`SELECT t.from_key, t.to_key FROM workflow_transitions t
		JOIN workflow_statuses a ON a.workflow_id = t.workflow_id AND a.key = t.from_key
		JOIN workflow_statuses b ON b.workflow_id = t.workflow_id AND b.key = t.to_key
		WHERE t.workflow_id = ? ORDER BY a.pos, b.pos`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var t workflow.Transition
		if err := rows.Scan(&t.From, &t.To); err != nil {
			rows.Close()
			return nil, err
		}
		w.Transitions = append(w.Transitions, t)
	}
	rows.Close()
	rows, err = q.Query(`SELECT key FROM projects WHERE workflow_id = ? ORDER BY key`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		w.Projects = append(w.Projects, k)
	}
	return w, rows.Err()
}

func DefaultWorkflowID(q Querier) (int64, error) {
	var id int64
	err := q.QueryRow(`SELECT id FROM workflows WHERE is_default`).Scan(&id)
	return id, err
}

// workflowOf — процесс проекта ("" — без проекта: процесс по умолчанию).
func workflowOf(q Querier, project string) (*workflow.Workflow, error) {
	var id int64
	var err error
	if project == "" {
		id, err = DefaultWorkflowID(q)
	} else {
		err = q.QueryRow(`SELECT workflow_id FROM projects WHERE key = ?`, project).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, i18n.NotFound("err.nf.project", project)
		}
	}
	if err != nil {
		return nil, err
	}
	return LoadWorkflow(q, id)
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

// migrationHook — точка отказа для тестов: вызывается посреди применения, после переезда карточек, до записи процесса.
var migrationHook func(step string) error

func (s *Store) Workflows(ctx context.Context) ([]*workflow.Workflow, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM workflows ORDER BY is_default DESC, name`)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	out := []*workflow.Workflow{}
	for _, id := range ids {
		w, err := LoadWorkflow(s.DB, id)
		if err != nil {
			return nil, err
		}
		out = append(out, onlyVisible(ctx, w))
	}
	return out, nil
}

func (s *Store) WorkflowOf(ctx context.Context, project string) (*workflow.Workflow, error) {
	w, err := workflowOf(s.DB, project)
	return onlyVisible(ctx, w), err
}

func (s *Store) Workflow(ctx context.Context, id int64) (*workflow.Workflow, error) {
	w, err := LoadWorkflow(s.DB, id)
	return onlyVisible(ctx, w), err
}

// onlyVisible — в процессе остаются только видимые читающему проекты.
func onlyVisible(ctx context.Context, w *workflow.Workflow) *workflow.Workflow {
	if w == nil || IsAdmin(ctx) {
		return w
	}
	keep := []string{}
	for _, k := range w.Projects {
		if canSee(ctx, k) {
			keep = append(keep, k)
		}
	}
	w.Projects = keep
	return w
}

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

// StatusInfo — статус глазами всех процессов (list_statuses без проекта).
type StatusInfo struct {
	Key       string   `json:"key"`
	Label     string   `json:"label"`
	Category  string   `json:"category"`
	Color     string   `json:"color"`
	Workflows []string `json:"workflows"`
}

func (s *Store) AllStatuses(ctx context.Context) ([]StatusInfo, error) {
	wfs, err := s.Workflows(ctx)
	if err != nil {
		return nil, err
	}
	var out []StatusInfo
	idx := map[string]int{}
	for _, w := range wfs {
		for _, st := range w.Statuses {
			k := st.Key + "\x1f" + st.Category
			if i, ok := idx[k]; ok {
				out[i].Workflows = append(out[i].Workflows, w.Name)
				continue
			}
			idx[k] = len(out)
			out = append(out, StatusInfo{Key: st.Key, Label: st.Label, Category: st.Category, Color: st.Color, Workflows: []string{w.Name}})
		}
	}
	return out, nil
}
