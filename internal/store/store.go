package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
	_ "modernc.org/sqlite"
)

// Статусов здесь нет: их задаёт процесс проекта (workflow.go). Логика доски
// идёт по категории статуса.

var PointScale = issue.PointScale

const (
	Owner      = issue.Owner
	TimeLayout = "2006-01-02T15:04:05.000Z"
	DateLayout = issue.DateLayout

	maxTitle = issue.MaxTitle
	MaxText  = issue.MaxText
)

// Разбор JQL, правка полей REST и текст отказа пакетной правки подставляет пакет jql (init): реестр полей живёт выше хранилища.
var (
	CompileJQL = func(Querier, Dialect, string, time.Time) (*JQLQuery, error) {
		panic(hookUnset("CompileJQL", "jql.go"))
	}
	CoercePatch = func(map[string]json.RawMessage) *string { panic(hookUnset("CoercePatch", "fields.go")) }
	BulkNothing = func() error { panic(hookUnset("BulkNothing", "fields.go")) }
)

func hookUnset(name, where string) string {
	return "store." + name + " is not set: package jql sets it in init (" + where + ")"
}

func init() {
	issue.CoercePatch = func(raw map[string]json.RawMessage) *string { return CoercePatch(raw) }
	issue.BulkNothing = func() error { return BulkNothing() }
}

func taskNotFound(id int64) error { return i18n.NotFound("err.nf.issue_id", id) }

// Task — задача в том виде, в каком её видят REST, MCP и шаблоны.
// Поля после Rank вычисляются при чтении и в базе не лежат.
type Task struct {
	ID          int64    `json:"id"`
	Key         string   `json:"key,omitempty"` // TSK-12; у задачи без проекта ключа нет
	Type        string   `json:"type"`          // task | bug | story | epic | subtask
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Status      string   `json:"status"`
	Project     string   `json:"project"`
	Priority    int      `json:"priority"` // 0 = P0 (критично) … 3 = P3 (низкий)
	Assignee    string   `json:"assignee"`
	Refs        string   `json:"refs"` // ветки, коммиты, пути к докам — свободный текст
	Tags        []string `json:"tags"`
	Due         string   `json:"due,omitempty"`            // YYYY-MM-DD
	Start       string   `json:"start_date,omitempty"`     // YYYY-MM-DD, начало (роадмап)
	Points      *int     `json:"estimate,omitempty"`       // story points
	Hours       *float64 `json:"estimate_hours,omitempty"` // необязательная оценка в часах
	Value       *int     `json:"value,omitempty"`          // ценность 1–5
	Rank        string   `json:"rank"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
	DoneAt      string   `json:"done_at,omitempty"`

	// Статус глазами процесса проекта.
	StatusLabel string `json:"status_label"`
	Category    string `json:"category"` // backlog | active | waiting | done | cancelled
	// Queue — статус с флагом «очередь»: взята, но не начата.
	// Категория при этом active, но «в работе» такая задача не считается.
	Queue bool `json:"queue,omitempty"`
	// NoLeave — страница задачи: из спринта в бэклог процесс не пускает. Считает
	// pageTask.
	NoLeave         bool   `json:"-"`
	StatusColor     string `json:"status_color,omitempty"`
	WorkflowID      int64  `json:"workflow_id"`
	ProjectName     string `json:"project_name,omitempty"`
	ProjectColor    string `json:"project_color,omitempty"`
	ProjectArchived bool   `json:"project_archived,omitempty"`
	ReadOnly        bool   `json:"read_only,omitempty"` // у читающего нет права писать в проект задачи (viewer)
	Seq             *int64 `json:"-"`

	// Релиз (fix version) — версия проекта задачи.
	FixVersionID *int64 `json:"fix_version_id,omitempty"`
	FixVersion   string `json:"fix_version,omitempty"`
	// Спринт задачи.
	SprintID    *int64 `json:"sprint_id,omitempty"`
	SprintName  string `json:"sprint,omitempty"`
	SprintState string `json:"sprint_state,omitempty"`
	// Учёт времени в минутах: явный остаток (nil — оценка минус потрачено),
	// действующий остаток и потрачено по журналу работ.
	ExplicitMin  *int    `json:"-"`
	RemainingMin *int    `json:"-"`
	SpentMin     int     `json:"-"`
	Spent        float64 `json:"spent_hours"`
	// RemainingHours — остаток для показа: явный или вычисленный.
	RemainingHours *float64 `json:"remaining_hours,omitempty"`

	PriorityLabel string   `json:"priority_label"`
	Score         *float64 `json:"score,omitempty"` // value / estimate — подсказка, не порядок
	Overdue       bool     `json:"overdue,omitempty"`
	OpenBlockers  []int64  `json:"open_blockers,omitempty"`
	// BlockedByOpen — ключи открытых блокеров (у задачи без проекта — #номер);
	// пусто, если блокеров нет или все закрыты.
	BlockedByOpen []string `json:"blocked_by_open"`
	// BlockerRefs — те же блокеры с названиями, для маркера «Blocked by KEY Title».
	BlockerRefs []BlockerRef `json:"-"`
	Parent      int64        `json:"parent,omitempty"`
	Subtasks    *Rollup      `json:"subtasks_summary,omitempty"`
	// LabelInfo — метки с именами и цветами (для интерфейса).
	LabelInfo []*Label `json:"-"`
	// LeftSprint — в списке закрытого спринта: задача была в нём при
	// завершении, потом переоткрыта и вынута (его состав заморожен).
	LeftSprint bool `json:"left_sprint,omitempty"`
	// Fields — значения полей-чеклистов; только для списков, включённых в проекте задачи.
	Fields map[string]*ChecklistBlock `json:"fields,omitempty"`
	// Warnings — предупреждения режима warn, принятые этим запросом (ack_warnings); только в ответе на правку.
	Warnings []string `json:"warnings,omitempty"`
	// Custom — tasks.custom как есть (JSON); отметки чеклистов.
	Custom string `json:"-"`
}

// Handle — как задачу называть людям: ключ, а без проекта — #номер.
func (t *Task) Handle() string {
	if t.Key != "" {
		return t.Key
	}
	return "#" + strconv.FormatInt(t.ID, 10)
}

// URL — адрес страницы задачи: единственное место, где он собирается.
func (t *Task) URL() string { return TaskHref(t.ID, t.Key) }

// URL — то же для конца связи.
func (r Ref) URL() string { return TaskHref(r.ID, r.Key) }

// Handle — то же для конца связи.
func (r Ref) Handle() string {
	if r.Key != "" {
		return r.Key
	}
	return "#" + strconv.FormatInt(r.ID, 10)
}

// Rollup — сводка по прямым подзадачам. Отменённые не считаются ни в итог, ни в готовое.
type Rollup struct {
	Total       int `json:"total"`
	Done        int `json:"done"`
	Points      int `json:"points"`
	DonePoints  int `json:"done_points"`
	Unestimated int `json:"unestimated"`
}

// Ref — задача на другом конце связи.
// BlockerRef — открытый блокер задачи: для маркера на карточке.
type BlockerRef struct {
	ID    int64
	Key   string
	Title string
}

// Handle — ключ блокера, а без проекта — #номер.
func (b BlockerRef) Handle() string {
	if b.Key != "" {
		return b.Key
	}
	return "#" + strconv.FormatInt(b.ID, 10)
}

// URL — адрес страницы блокера (/browse/KEY).
func (b BlockerRef) URL() string { return TaskHref(b.ID, b.Key) }

type Ref struct {
	ID          int64  `json:"id"`
	Key         string `json:"key,omitempty"`
	Type        string `json:"type"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	StatusLabel string `json:"status_label"`
	Category    string `json:"category"`
	StatusColor string `json:"status_color,omitempty"`
	Priority    int    `json:"priority"`
	Points      *int   `json:"estimate,omitempty"`
	// Hidden — задача из проекта, который читающему не виден: ни номера, ни заголовка.
	Hidden bool `json:"hidden,omitempty"`
}

// Relations — связи задачи, показанные с её стороны.
type Relations struct {
	Blocks       []Ref `json:"blocks"`
	BlockedBy    []Ref `json:"blocked_by"`
	RelatesTo    []Ref `json:"relates_to"`
	Parent       *Ref  `json:"parent,omitempty"`
	Subtasks     []Ref `json:"subtasks"`
	Duplicates   []Ref `json:"duplicates"`
	DuplicatedBy []Ref `json:"duplicated_by"`
}

// Entry — запись журнала: комментарий автора или событие (статус, поля, связи).
type Entry struct {
	ID     int64   `json:"id"`
	Kind   string  `json:"kind"` // comment | event
	Author string  `json:"author"`
	Text   string  `json:"text"`
	At     string  `json:"at"`
	Ev     *i18n.M `json:"-"` // событие с ключом: ключ и аргументы; у прежних записей и комментариев nil
	// Changes — события с ключом, разобранные на изменения полей для ленты задачи.
	Changes []actChange `json:"-"`
	// Правка и удаление комментариев.
	EditedAt  string     `json:"edited_at,omitempty"`
	DeletedAt string     `json:"deleted_at,omitempty"`
	DeletedBy string     `json:"deleted_by,omitempty"`
	Revisions int        `json:"revisions,omitempty"` // сколько прежних текстов в истории
	History   []Revision `json:"-"`                   // для страницы задачи
}

type TaskDetail struct {
	Task
	Relations Relations `json:"relations"`
	Log       []Entry   `json:"log"`
	// Allowed — куда можно перевести задачу из текущего статуса.
	Allowed []workflow.WStatus `json:"allowed_statuses"`
	// Worklog — журнал работ, свежие сверху.
	Worklog []*Worklog `json:"worklog"`
	// Attachments — вложения.
	Attachments []*Attachment `json:"attachments"`
	// Watchers — кто следит.
	Watchers []Watcher `json:"watchers"`
}

type Store struct {
	DB *sql.DB
	// Dialect — диалект: расхождения SQLite и Postgres (dialect.go).
	Dialect Dialect
	// f — Features: возможности, у которых SQL и аргументы разные (dialect.go). Тот же объект, что и d.
	f Features
	// mu сериализует запись: проверка цикла и вставка связи должны видеть одно
	// и то же состояние, а соединение у нас всё равно одно.
	mu           sync.Mutex
	Now          func() time.Time
	archiveAfter time.Duration
	// Snapshot — резервная копия перед миграцией карточек и удалением
	// проекта (backup.go). nil — без копии (тесты).
	Snapshot func(context.Context) error
	// schemaBackupDir — каталог снимка перед миграцией схемы.
	schemaBackupDir string
	// Files — содержимое вложений (attachments.go); nil — вложения выключены.
	Files *Files
}

// OpenStore открывает базу и доводит схему до текущей. schemaBackupDir — куда класть снимок
// перед миграцией (пусто — без снимка).
func OpenStore(path string, archiveAfter time.Duration, schemaBackupDir ...string) (*Store, error) {
	// secure_delete: стёртое (история комментария, удалённые записи) затирается
	// нулями в файле базы, а не лежит в свободных страницах до перезаписи.
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=secure_delete(1)"
	if path != ":memory:" {
		dsn += "&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// Одно соединение: SQLite всё равно пишет по одному, а :memory: в тестах
	// иначе была бы своей базой на каждое соединение.
	db.SetMaxOpenConns(1)
	s := &Store{DB: db, Dialect: sqliteDialect{}, f: sqliteDialect{}, Now: time.Now, archiveAfter: archiveAfter}
	if len(schemaBackupDir) > 0 && path != ":memory:" {
		s.schemaBackupDir = schemaBackupDir[0]
	}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("migration: %w", err)
	}
	if err := s.EnsureOwner(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("owner: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.DB.Close() }

func (s *Store) Stamp() string { return s.Now().UTC().Format(TimeLayout) }

func PriorityLabel(p int) string { return issue.PriorityLabel(p) }

func NormAssignee(a string) string { return issue.NormAssignee(a) }

func searchText(title, desc, refs, project string) string {
	return strings.ToLower(title + "\n" + desc + "\n" + refs + "\n" + project)
}

func authorOr(a string) string {
	a = strings.TrimSpace(a)
	if a == "" {
		return "api"
	}
	if strings.EqualFold(a, "owner") {
		return Owner
	}
	return a
}

// logTx пишет событие в журнал задачи: ключ и аргументы, а в text — запасной текст на языке по умолчанию.
func (s *Store) logTx(tx *sql.Tx, id int64, author string, e i18n.M) error {
	_, err := s.logIDTx(tx, id, author, e)
	return err
}

// logIDTx — то же, с номером записи.
func (s *Store) logIDTx(tx *sql.Tx, id int64, author string, e i18n.M) (int64, error) {
	return InsertID(tx, `INSERT INTO entries(task_id, kind, author, text, at, key, args) VALUES (?, 'event', ?, ?, ?, ?, ?)`,
		id, author, evPlain(e), s.Stamp(), e.Key, marshalArgs(e.Args))
}

// taskFrom — задача вместе со своим статусом глазами процесса (task_state).
const taskFrom = `tasks t JOIN task_state st ON st.task_id = t.id LEFT JOIN versions fv ON fv.id = t.fix_version LEFT JOIN sprints sp ON sp.id = t.sprint`

const taskCols = `t.id, t.title, t.description, t.status, COALESCE(t.project, ''), t.priority, t.assignee, t.refs,
	t.due, t.points, t.hours, t.value, t.rank, t.created_at, t.updated_at, t.done_at,
	st.label, st.category, st.color, st.workflow_id, st.project_name, st.project_color, st.project_archived,
	t.type, t.seq, st.project_prefix, t.fix_version, COALESCE(fv.name, ''), t.sprint, COALESCE(sp.name, ''), COALESCE(sp.state, ''),
	t.remaining_min, (SELECT COALESCE(SUM(w.minutes), 0) FROM worklogs w WHERE w.task_id = t.id), t.start_date, st.queue, t.custom`

type scanner interface{ Scan(dest ...any) error }

func scanTask(r scanner) (*Task, error) {
	var t Task
	var due, doneAt, start sql.NullString
	var points, value sql.NullInt64
	var hours sql.NullFloat64
	var seq, fixv, spr sql.NullInt64
	var remaining sql.NullInt64
	var prefix string
	if err := r.Scan(&t.ID, &t.Title, &t.Description, &t.Status, &t.Project, &t.Priority, &t.Assignee, &t.Refs,
		&due, &points, &hours, &value, &t.Rank, &t.CreatedAt, &t.UpdatedAt, &doneAt,
		&t.StatusLabel, &t.Category, &t.StatusColor, &t.WorkflowID, &t.ProjectName, &t.ProjectColor, &t.ProjectArchived,
		&t.Type, &seq, &prefix, &fixv, &t.FixVersion, &spr, &t.SprintName, &t.SprintState, &remaining, &t.SpentMin, &start, &t.Queue, &t.Custom); err != nil {
		return nil, err
	}
	if seq.Valid {
		v := seq.Int64
		t.Seq = &v
		t.Key = taskKey(prefix, t.Seq)
	}
	if fixv.Valid {
		v := fixv.Int64
		t.FixVersionID = &v
	}
	if spr.Valid {
		v := spr.Int64
		t.SprintID = &v
	}
	if remaining.Valid {
		v := int(remaining.Int64)
		t.ExplicitMin = &v
	}
	t.Spent = minToHours(t.SpentMin)
	t.Due, t.DoneAt, t.Start = due.String, doneAt.String, start.String
	if points.Valid {
		p := int(points.Int64)
		t.Points = &p
	}
	if hours.Valid {
		h := hours.Float64
		t.Hours = &h
	}
	if value.Valid {
		v := int(value.Int64)
		t.Value = &v
	}
	if t.RemainingMin = remainingMin(t.ExplicitMin, t.Hours, t.SpentMin); t.RemainingMin != nil {
		h := minToHours(*t.RemainingMin)
		t.RemainingHours = &h
	}
	return &t, nil
}

func getTx(q Querier, id int64) (*Task, error) {
	t, err := scanTask(q.QueryRow(`SELECT `+taskCols+` FROM `+taskFrom+` WHERE t.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, taskNotFound(id)
	}
	return t, err
}

// decorate дописывает вычисляемые поля: теги, открытые блокеры, родителя, сводку
// подзадач, просрочку и score.
func (s *Store) decorate(ctx context.Context, tasks []*Task) error {
	return s.decorateIn(ctx, s.DB, tasks)
}

// decorateIn — decorate поверх заданного соединения: в dry-run это транзакция,
// иначе при единственном соединении в пуле запрос завис бы, а сделанные шагами
// правки не были бы видны.
func (s *Store) decorateIn(ctx context.Context, q ctxQuerier, tasks []*Task) error {
	if len(tasks) == 0 {
		return nil
	}
	if err := s.decorateChecklists(q, tasks); err != nil {
		return err
	}
	byID := map[int64]*Task{}
	for _, t := range tasks {
		byID[t.ID] = t
		t.Tags = []string{}
		t.BlockedByOpen = []string{}
		t.PriorityLabel = PriorityLabel(t.Priority)
		t.ReadOnly = !PrincipalOf(ctx).canWrite(t.Project)
		if t.Value != nil && t.Points != nil && *t.Points > 0 {
			sc := scoreOf(*t.Value, *t.Points)
			t.Score = &sc
		}
		if t.Due != "" && !workflow.IsClosed(t.Category) && t.Due < s.Now().Format(DateLayout) {
			t.Overdue = true
		}
	}
	labels := map[string]*Label{}
	rows, err := q.QueryContext(ctx, `SELECT g.task_id, l.key, l.name, l.color FROM task_tags g JOIN labels l ON l.key = g.tag ORDER BY l.key`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var l Label
		if err := rows.Scan(&id, &l.Key, &l.Name, &l.Color); err != nil {
			rows.Close()
			return err
		}
		if t := byID[id]; t != nil {
			if labels[l.Key] == nil {
				labels[l.Key] = &l
			}
			t.Tags = append(t.Tags, l.Key)
			t.LabelInfo = append(t.LabelInfo, labels[l.Key])
		}
	}
	rows.Close()

	rows, err = q.QueryContext(ctx, `SELECT l.kind, l.src, l.dst, ost.category, o.points, o.title, o.seq, ost.project_prefix, o.project
		FROM task_links l JOIN tasks o ON o.id = CASE l.kind WHEN '`+linkBlocks+`' THEN l.src ELSE l.dst END
		JOIN task_state ost ON ost.task_id = o.id
		WHERE l.kind IN ('`+linkBlocks+`', 'parent') ORDER BY l.src`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, cat string
		var src, dst int64
		var pts, oseq sql.NullInt64
		var otitle, oprefix string
		var oproject sql.NullString
		if err := rows.Scan(&kind, &src, &dst, &cat, &pts, &otitle, &oseq, &oprefix, &oproject); err != nil {
			return err
		}
		switch kind {
		case linkBlocks: // o — блокер src; интересует блокируемая dst
			if t := byID[dst]; t != nil && !workflow.IsClosed(cat) && canSee(ctx, oproject.String) {
				t.OpenBlockers = append(t.OpenBlockers, src)
				var sq *int64
				if oseq.Valid {
					sq = &oseq.Int64
				}
				br := BlockerRef{ID: src, Key: taskKey(oprefix, sq), Title: otitle}
				t.BlockerRefs = append(t.BlockerRefs, br)
				t.BlockedByOpen = append(t.BlockedByOpen, br.Handle())
			}
		case "parent": // o — подзадача dst
			if t := byID[dst]; t != nil {
				t.Parent = src
			}
			if t := byID[src]; t != nil && cat != "cancelled" {
				if t.Subtasks == nil {
					t.Subtasks = &Rollup{}
				}
				r := t.Subtasks
				r.Total++
				if pts.Valid {
					r.Points += int(pts.Int64)
				} else {
					r.Unestimated++
				}
				if cat == "done" {
					r.Done++
					if pts.Valid {
						r.DonePoints += int(pts.Int64)
					}
				}
			}
		}
	}
	return rows.Err()
}

func (s *Store) Get(ctx context.Context, id int64) (*Task, error) {
	if err := s.CanSeeTask(ctx, id); err != nil {
		return nil, err
	}
	t, err := getTx(s.DB, id)
	if err != nil {
		return nil, err
	}
	if err := s.decorate(ctx, []*Task{t}); err != nil {
		return nil, err
	}
	return t, nil
}

func (s *Store) Detail(ctx context.Context, id int64) (*TaskDetail, error) {
	t, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	d := &TaskDetail{Task: *t, Relations: Relations{
		Blocks: []Ref{}, BlockedBy: []Ref{}, RelatesTo: []Ref{}, Subtasks: []Ref{}, Duplicates: []Ref{}, DuplicatedBy: []Ref{},
	}, Log: []Entry{}, Allowed: []workflow.WStatus{}}
	w, err := LoadWorkflow(s.DB, t.WorkflowID)
	if err != nil {
		return nil, err
	}
	if !t.ProjectArchived {
		d.Allowed = append(d.Allowed, w.AllowedFrom(t.Status)...)
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT l.kind, l.src = ?, o.id, o.type, o.seq, ost.project_prefix, o.title, o.status, ost.label, ost.category, ost.color, o.priority, o.points, o.project
		FROM task_links l JOIN tasks o ON o.id = CASE WHEN l.src = ? THEN l.dst ELSE l.src END
		JOIN task_state ost ON ost.task_id = o.id
		WHERE l.src = ? OR l.dst = ? ORDER BY o.rank`, id, id, id, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var kind string
		var outgoing bool
		var r Ref
		var pts, seq sql.NullInt64
		var prefix string
		var oproject sql.NullString
		if err := rows.Scan(&kind, &outgoing, &r.ID, &r.Type, &seq, &prefix, &r.Title, &r.Status, &r.StatusLabel, &r.Category, &r.StatusColor, &r.Priority, &pts, &oproject); err != nil {
			rows.Close()
			return nil, err
		}
		if !canSee(ctx, oproject.String) {
			// Связь видна, а задача за ней — нет: остаётся пустая ссылка без номера и без текста.
			r = Ref{Hidden: true}
			seq.Valid, pts.Valid = false, false
		}
		if seq.Valid {
			r.Key = taskKey(prefix, &seq.Int64)
		}
		if pts.Valid {
			p := int(pts.Int64)
			r.Points = &p
		}
		rel := &d.Relations
		switch {
		case kind == linkBlocks && outgoing:
			rel.Blocks = append(rel.Blocks, r)
		case kind == linkBlocks:
			rel.BlockedBy = append(rel.BlockedBy, r)
		case kind == "relates_to":
			rel.RelatesTo = append(rel.RelatesTo, r)
		case kind == "parent" && outgoing:
			rel.Subtasks = append(rel.Subtasks, r)
		case kind == "parent":
			rr := r
			rel.Parent = &rr
		case kind == "duplicates" && outgoing:
			rel.Duplicates = append(rel.Duplicates, r)
		case kind == "duplicates":
			rel.DuplicatedBy = append(rel.DuplicatedBy, r)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if d.Worklog, err = s.scanWorklogs(s.DB, `task_id = ?`, id); err != nil {
		return nil, err
	}
	if d.Attachments, err = scanAttachments(s.DB, `task_id = ?`, id); err != nil {
		return nil, err
	}
	if d.Watchers, err = watchersOf(s.DB, id); err != nil {
		return nil, err
	}
	rd := s.renderer(ctx)
	rows, err = s.DB.QueryContext(ctx, `SELECT id, kind, author, text, at, edited_at, deleted_at, deleted_by, key, args FROM entries WHERE task_id = ? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	var touched []int
	for rows.Next() {
		var e Entry
		var edited, deleted, by, key, args sql.NullString
		if err := rows.Scan(&e.ID, &e.Kind, &e.Author, &e.Text, &e.At, &edited, &deleted, &by, &key, &args); err != nil {
			rows.Close()
			return nil, err
		}
		rd.fill(&e, key, args)
		e.EditedAt, e.DeletedAt, e.DeletedBy = edited.String, deleted.String, by.String
		if e.EditedAt != "" || e.DeletedAt != "" {
			touched = append(touched, len(d.Log))
		}
		d.Log = append(d.Log, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, i := range touched {
		if d.Log[i].History, err = revisionsOf(s.DB, d.Log[i].ID); err != nil {
			return nil, err
		}
		d.Log[i].Revisions = len(d.Log[i].History)
	}
	d.Log = s.RedactLog(ctx, d.Log)
	return d, nil
}

// Filter — фильтры списка. Пустые поля не фильтруют.
type Filter struct {
	Status          []string // ключи статусов; несколько через запятую в REST
	Category        []string // backlog, active, waiting, done, cancelled
	Type            []string // task, bug, story, epic, subtask
	FixVersion      string   // номер версии, "none" — без версии; имя — во всех проектах
	Sprint          string   // номер спринта, "active" — идущие, "none" — вне спринта; имя — во всех проектах
	Project         string
	Tag             string
	Q               string // поиск по заголовку, описанию, ссылкам; "#12" или "12" ищет и по номеру
	Assignee        string // "mine" — владелец, "agents" — любой не-владелец, иначе точное имя, "none" — без исполнителя
	Priority        *int
	Blocked         bool   // есть открытые блокеры по связям blocked_by (статуса blocked нет)
	HasOpenBlockers bool   // то же; оставлено для прежних клиентов
	Parent          int64  // прямые подзадачи
	ParentRef       string // то же ключом (TSK-12); разрешается в List
	DueBefore       string
	Unestimated     bool
	Backlog         bool   // категория backlog в порядке ранга
	IncludeArchived bool   // закрытые старше archiveAfter
	ArchivedProject bool   // и задачи проектов в архиве (по умолчанию скрыты, кроме фильтра по самому проекту)
	Sort            string // rank | priority | updated | score | due | created
	Limit           int
	// JQL — запрос на языке запросов (jql.go); его ORDER BY важнее Sort, а
	// упомянутый в нём project показывает и проекты в архиве.
	JQL string
	// IDs — только эти задачи (вместе с архивом и давно закрытыми).
	IDs []int64
	// CountInto — не выбирать задачи, а посчитать их сюда (без Limit).
	CountInto *int
}

// Маркер «Blocked» — одно определение: связь вида linkBlocks, чей блокер (src) ещё
// не в закрытой категории.
const (
	// linkBlocks — вид связи «src блокирует dst» в task_links (CHECK в схеме).
	linkBlocks = "blocks"
	// closedCategoriesSQL — закрытые категории для SQL; то же, что isClosed в Go.
	closedCategoriesSQL = `'done', 'cancelled'`
	// LegacyBlockedKey — ключ удалённого статуса Blocked: `status = blocked` в старых запросах и
	// фильтрах читается как «есть открытые блокеры». Статус с таким ключом, заведённый владельцем
	// позже, имеет приоритет.
	LegacyBlockedKey = "blocked"
)

const OpenBlockerSQL = `EXISTS (SELECT 1 FROM task_links l JOIN task_state bs ON bs.task_id = l.src
	WHERE l.kind = '` + linkBlocks + `' AND l.dst = t.id AND bs.category NOT IN (` + closedCategoriesSQL + `))`

// scoreOf — score задачи: value / estimate, округлённый до сотых. scoreOrderSQL —
// тот же порядок в SQL для sort=score (без значения или оценки — в конец). Они
// обязаны совпадать: правя формулу, правьте обе (стережёт TestScoreOrderMatchesScoreOf).
func scoreOf(value, points int) float64 {
	sc := float64(value) / float64(points)
	return float64(int(sc*100+0.5)) / 100
}

const scoreOrderSQL = `(t.value IS NULL OR t.points IS NULL), CAST(t.value AS REAL) / t.points DESC`

func (s *Store) List(ctx context.Context, f Filter) ([]*Task, error) {
	var where []string
	var args []any
	if vis, va := VisSQL(ctx, "t.project"); vis != "" {
		where = append(where, vis)
		args = append(args, va...)
	}
	if f.Backlog {
		f.Category = []string{"backlog"}
		// Общий бэклог — то, что не взято в открытый спринт; вернувшиеся из закрытого видны.
		where = append(where, "(t.sprint IS NULL OR sp.state = 'closed')")
		if f.Sort == "" {
			f.Sort = "rank"
		}
	}
	in := func(col string, vals []string) {
		ph := make([]string, len(vals))
		for i, v := range vals {
			ph[i] = "?"
			args = append(args, v)
		}
		where = append(where, col+" IN ("+strings.Join(ph, ",")+")")
	}
	if len(f.Status) > 0 {
		for _, st := range f.Status {
			var n int
			if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM workflow_statuses WHERE key = ?`, st).Scan(&n); err != nil {
				return nil, err
			}
			if n == 0 {
				if strings.EqualFold(st, LegacyBlockedKey) {
					return nil, i18n.Invalid("err.task.blocked_gone")
				}
				return nil, i18n.Invalid("err.task.status_unknown", st)
			}
		}
		in("t.status", f.Status)
	}
	if len(f.Category) > 0 {
		for _, c := range f.Category {
			if !workflow.ValidCategory(c) {
				return nil, i18n.Invalid("err.jql.category", c)
			}
		}
		in("st.category", f.Category)
	}
	if len(f.Type) > 0 {
		for i, v := range f.Type {
			t, err := NormType(v)
			if err != nil {
				return nil, err
			}
			f.Type[i] = t
		}
		in("t.type", f.Type)
	}
	switch v := strings.TrimSpace(f.FixVersion); {
	case v == "":
	case strings.EqualFold(v, "none"):
		where = append(where, "t.fix_version IS NULL")
	default:
		if n, err := strconv.ParseInt(strings.TrimPrefix(v, "#"), 10, 64); err == nil {
			where = append(where, "t.fix_version = ?")
			args = append(args, n)
		} else {
			where = append(where, "fv.name = ?")
			args = append(args, v)
		}
	}
	switch v := strings.TrimSpace(f.Sprint); {
	case v == "":
	case strings.EqualFold(v, "none"), strings.EqualFold(v, "backlog"):
		where = append(where, "t.sprint IS NULL")
	case strings.EqualFold(v, "active"):
		where = append(where, "sp.state = 'active'")
	default:
		// Состав спринта: текущий по tasks.sprint и замороженный у закрытого
		// (там и задачи, переоткрытые и вынутые после завершения).
		if n, err := strconv.ParseInt(strings.TrimPrefix(v, "#"), 10, 64); err == nil {
			where = append(where, "(t.sprint = ? OR t.id IN (SELECT task_id FROM sprint_tasks WHERE sprint_id = ?))")
			args = append(args, n, n)
		} else {
			where = append(where, `(sp.name = ? OR t.id IN (SELECT m.task_id FROM sprint_tasks m JOIN sprints x ON x.id = m.sprint_id
				WHERE x.name = ?))`)
			args = append(args, v, v)
		}
	}
	var jq *JQLQuery
	if strings.TrimSpace(f.JQL) != "" {
		var err error
		if jq, err = CompileJQL(s.DB, s.Dialect, f.JQL, s.Now()); err != nil {
			return nil, err
		}
		if jq.Where != "" {
			where = append(where, jq.Where)
			args = append(args, jq.Args...)
		}
	}
	if len(f.IDs) > 0 {
		ph := make([]string, len(f.IDs))
		for i, id := range f.IDs {
			ph[i] = "?"
			args = append(args, id)
		}
		where = append(where, "t.id IN ("+strings.Join(ph, ",")+")")
		f.ArchivedProject, f.IncludeArchived = true, true
	}
	if f.Project != "" {
		where = append(where, "t.project = ?")
		args = append(args, f.Project)
	} else if !f.ArchivedProject && (jq == nil || !jq.Projects) {
		where = append(where, "NOT st.project_archived")
	}
	if f.Tag != "" {
		where = append(where, "EXISTS (SELECT 1 FROM task_tags g WHERE g.task_id = t.id AND g.tag = ?)")
		args = append(args, strings.ToLower(strings.TrimPrefix(f.Tag, "#")))
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		cond, targs := TextMatch("t.search", strings.ToLower(q))
		args = append(args, targs...)
		if n, err := strconv.ParseInt(strings.TrimPrefix(q, "#"), 10, 64); err == nil {
			cond += " OR t.id = ?"
			args = append(args, n)
		} else if reKey.MatchString(q) {
			if id, err := ResolveRef(s.DB, q); err == nil {
				cond += " OR t.id = ?"
				args = append(args, id)
			}
		}
		where = append(where, "("+cond+")")
	}
	switch a := strings.TrimSpace(f.Assignee); a {
	case "":
	case "mine":
		where = append(where, "t.assignee = ?")
		args = append(args, Owner)
	case "agents":
		where = append(where, "t.assignee <> '' AND t.assignee <> ?")
		args = append(args, Owner)
	case "none":
		where = append(where, "t.assignee = ''")
	default:
		where = append(where, "t.assignee = ?")
		args = append(args, NormAssignee(a))
	}
	if f.Priority != nil {
		where = append(where, "t.priority = ?")
		args = append(args, *f.Priority)
	}
	if f.Blocked {
		where = append(where, OpenBlockerSQL)
	}
	if f.HasOpenBlockers {
		where = append(where, OpenBlockerSQL)
	}
	if f.ParentRef != "" {
		id, err := ResolveRef(s.DB, f.ParentRef)
		if err != nil {
			return nil, err
		}
		f.Parent = id
	}
	if f.Parent != 0 {
		where = append(where, "EXISTS (SELECT 1 FROM task_links p WHERE p.kind = 'parent' AND p.src = ? AND p.dst = t.id)")
		args = append(args, f.Parent)
	}
	if f.DueBefore != "" {
		if err := issue.CheckDue(f.DueBefore); err != nil {
			return nil, err
		}
		where = append(where, "t.due IS NOT NULL AND t.due < ?")
		args = append(args, f.DueBefore)
	}
	if f.Unestimated {
		// Эпик без своей оценки не «неоценён»: у него сумма подзадач.
		where = append(where, "t.points IS NULL AND NOT EXISTS (SELECT 1 FROM task_links e WHERE e.kind = 'parent' AND e.src = t.id)")
	}
	if !f.IncludeArchived && jq == nil && s.archiveAfter > 0 {
		where = append(where, "NOT (st.category IN ('done', 'cancelled') AND t.done_at < ?)")
		args = append(args, s.Now().Add(-s.archiveAfter).UTC().Format(TimeLayout))
	}
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	if f.CountInto != nil {
		return nil, s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+taskFrom+cond, args...).Scan(f.CountInto)
	}
	q := `SELECT ` + taskCols + ` FROM ` + taskFrom + cond
	switch {
	case jq != nil && jq.Order != "":
		q += jq.Order
	case f.Sort == "rank":
		q += " ORDER BY t.rank"
	case f.Sort == "" || f.Sort == "priority":
		q += " ORDER BY t.priority, t.updated_at DESC"
	case f.Sort == "updated":
		q += " ORDER BY t.updated_at DESC"
	case f.Sort == "created":
		q += " ORDER BY t.id DESC"
	case f.Sort == "score":
		q += " ORDER BY " + scoreOrderSQL + ", t.rank"
	case f.Sort == "due":
		q += " ORDER BY t.due IS NULL, t.due, t.priority"
	default:
		return nil, i18n.Invalid("err.task.sort", f.Sort)
	}
	if f.Limit > 0 {
		// #nosec G202 -- Limit — int
		q += " LIMIT " + strconv.Itoa(f.Limit)
	}
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	var out []*Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if out == nil {
		out = []*Task{}
	}
	// Список спринта по номеру или имени: задачи из замороженного состава,
	// которые сейчас не в нём, — переоткрытые и вынутые.
	if v := strings.TrimSpace(f.Sprint); v != "" && !strings.EqualFold(v, "active") && !strings.EqualFold(v, "none") && !strings.EqualFold(v, "backlog") {
		n, nerr := strconv.ParseInt(strings.TrimPrefix(v, "#"), 10, 64)
		for _, t := range out {
			if nerr == nil {
				t.LeftSprint = t.SprintID == nil || *t.SprintID != n
			} else {
				t.LeftSprint = t.SprintName != v
			}
		}
	}
	return out, s.decorate(ctx, out)
}

// TextMatch — условие «col содержит v»; и col, и v приходят в нижнем регистре. LIKE … ESCAPE —
// единственный оператор, который ходит в триграммный GIN Postgres (strpos индекс не использует).
func TextMatch(col, v string) (string, []any) {
	return col + ` LIKE ? ESCAPE '\'`, []any{"%" + likeEscape(v) + "%"}
}

func likeEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func (s *Store) Assignees(ctx context.Context) ([]string, error) {
	return s.strings(ctx, `SELECT assignee FROM tasks WHERE assignee <> ''`+AndVis(ctx, "project")+` GROUP BY assignee ORDER BY `+s.Dialect.ByteOrder("assignee"))
}

func (s *Store) strings(ctx context.Context, q string) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Patch — частичное изменение задачи; правила его применения — в internal/issue.
type Patch = issue.Patch

func optID(p *int64) string { return issue.OptID(p) }

func optInt(p *int) string { return issue.OptInt(p) }

func OptStr(s string) string { return issue.OptStr(s) }

func yesNo(b bool) i18n.K {
	if b {
		return i18n.Key("ev.v.yes")
	}
	return i18n.Key("ev.v.no")
}

func textChange(field Fld, old string, reason Paren) i18n.M {
	return issue.TextChange(field, old, reason)
}

func stOf(w *workflow.Workflow, st *workflow.WStatus) St { return issue.StOf(w, st) }

func tagsTx(tx *sql.Tx, id int64) ([]string, error) {
	rows, err := tx.Query(`SELECT tag FROM task_tags WHERE task_id = ? ORDER BY tag`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Пакетная правка — её решения и ошибки живут в internal/issue; здесь только имена для адаптеров.
type (
	BulkFailure  = issue.BulkFailure
	BulkError    = issue.BulkError
	BulkInput    = issue.BulkInput
	FlexRef      = issue.FlexRef
	TaskWarnings = issue.TaskWarnings
	SprintDelta  = issue.SprintDelta
)

const BulkMax = issue.BulkMax

// BulkResult — итог пакета: задачи после правки и спринты, чей состав
// изменился, — SP до и после, ёмкость, velocity.
type BulkResult struct {
	Tasks   []*Task       `json:"tasks"`
	Count   int           `json:"count"`
	DryRun  bool          `json:"dry_run,omitempty"`
	Sprints []SprintDelta `json:"sprints,omitempty"`
	// Warnings — принятые (ack_warnings) предупреждения режима warn по задачам.
	Warnings []TaskWarnings `json:"warnings,omitempty"`
}

func openBlockersTx(tx *sql.Tx, id int64) ([]int64, error) {
	rows, err := tx.Query(`SELECT l.src FROM task_links l JOIN task_state bs ON bs.task_id = l.src
		WHERE l.kind = '`+linkBlocks+`' AND l.dst = ? AND bs.category NOT IN (`+closedCategoriesSQL+`) ORDER BY l.src`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func HashList(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = "#" + strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ", ")
}

func (s *Store) Comment(ctx context.Context, id int64, author, text string) (*Entry, error) {
	if err := s.canWriteTask(ctx, id); err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, i18n.Invalid("err.comment.empty")
	}
	if err := issue.CheckText(i18n.Key("err.w.comment"), text); err != nil {
		return nil, err
	}
	author = authorOr(author)
	var e Entry
	err := s.Write(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE tasks SET updated_at = ? WHERE id = ?`, s.Stamp(), id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return i18n.NotFound("err.nf.ref", id)
		}
		e = Entry{Kind: "comment", Author: author, Text: text, At: s.Stamp()}
		c := &issue.EntryAppended{Task: id, Author: e.Author, Comment: e.Text}
		err = s.effects(tx).Emit(c)
		e.ID = c.ID
		return err
	})
	if err != nil {
		return nil, err
	}
	return &e, nil
}

// Move ставит задачу бэклога перед before или после after (ровно одно из двух),
// тоже из бэклога. Если ключ от этого стал длиннее rankMaxLen, ранги всей доски
// пересчитываются той же транзакцией.
func (s *Store) Move(ctx context.Context, id, before, after int64, author string) (*Task, error) {
	if err := s.writeIDs(ctx, id, before, after); err != nil {
		return nil, err
	}
	if (before == 0) == (after == 0) {
		return nil, i18n.Invalid("err.rank.before_after")
	}
	target := before + after
	if target == id {
		return nil, i18n.Invalid("err.rank.self")
	}
	err := s.Write(ctx, func(tx *sql.Tx) error {
		var tr string
		for _, x := range []int64{id, target} {
			t, err := getTx(tx, x)
			if err != nil {
				return err
			}
			if t.Category != "backlog" {
				return i18n.Invalid("err.rank.not_backlog", taskLabel(tx, x), t.StatusLabel)
			}
			if x == id && t.ProjectArchived {
				return i18n.Invalid("err.rank.archived", t.Project, taskLabel(tx, x))
			}
			tr = t.Rank
		}
		var nb sql.NullString
		var rank string
		var msg i18n.M
		if before != 0 {
			if err := tx.QueryRow(`SELECT MAX(rank) FROM tasks WHERE rank < ? AND id <> ?`, tr, id).Scan(&nb); err != nil {
				return err
			}
			rank = rankBetween(nb.String, tr)
			msg = ev("ev.backlog_before", taskLabel(tx, target))
		} else {
			if err := tx.QueryRow(`SELECT MIN(rank) FROM tasks WHERE rank > ? AND id <> ?`, tr, id).Scan(&nb); err != nil {
				return err
			}
			rank = rankBetween(tr, nb.String)
			msg = ev("ev.backlog_after", taskLabel(tx, target))
		}
		if _, err := tx.Exec(`UPDATE tasks SET rank = ?, updated_at = ? WHERE id = ?`, rank, s.Stamp(), id); err != nil {
			return err
		}
		if err := s.logTx(tx, id, authorOr(author), msg); err != nil {
			return err
		}
		if len(rank) > rankMaxLen {
			return rebalanceTx(tx)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

// rebalanceTx раздаёт всем задачам короткие равномерные ранги в прежнем порядке.
// Сначала всем — временные ключи заведомо выше любых настоящих (иначе UNIQUE(rank)
// споткнулся бы о ещё не переписанного соседа), потом окончательные. Ранг — служебное поле:
// в журнал не пишется, updated_at не трогает.
func rebalanceTx(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT id FROM tasks ORDER BY rank`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		tmp := strings.Repeat("z", rankMaxLen+8) + strconv.FormatInt(id, 36) + "1"
		if _, err := tx.Exec(`UPDATE tasks SET rank = ? WHERE id = ?`, tmp, id); err != nil {
			return err
		}
	}
	for i, k := range spacedRanks(len(ids)) {
		if _, err := tx.Exec(`UPDATE tasks SET rank = ? WHERE id = ?`, k, ids[i]); err != nil {
			return err
		}
	}
	return nil
}

type Summary struct {
	PointsByStatus  map[string]int `json:"points_by_status"`
	PointsByProject map[string]int `json:"open_points_by_project"`
	Remaining       int            `json:"remaining_points"` // всё незакрытое
	Unestimated     int            `json:"unestimated_open"`
	Open            int            `json:"open_tasks"`
	// ByStatus — то же, что PointsByStatus, с подписями и в порядке категорий.
	ByStatus []StatusPoints `json:"by_status"`
	// ArchivedProjects — посчитаны ли задачи проектов в архиве.
	ArchivedProjects bool `json:"archived_projects"`
}

type StatusPoints struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Color    string `json:"color,omitempty"`
	Category string `json:"category"`
	Points   int    `json:"points"`
}

// Summary — итоги для шапки бэклога: очки по статусам (без архива) и по проектам
// (только незакрытое), остаток работы и сколько не оценено.
func (s *Store) Summary(ctx context.Context, archivedProjects bool) (*Summary, error) {
	tasks, err := s.List(ctx, Filter{ArchivedProject: archivedProjects})
	if err != nil {
		return nil, err
	}
	return Summarize(tasks, archivedProjects), nil
}

// Summarize — итоги по заданному списку: так шапка бэклога считает ровно то, что показывает список.
func Summarize(tasks []*Task, archivedProjects bool) *Summary {
	sum := &Summary{PointsByStatus: map[string]int{}, PointsByProject: map[string]int{}, ByStatus: []StatusPoints{},
		ArchivedProjects: archivedProjects}
	idx := map[string]int{}
	for _, t := range tasks {
		p := 0
		if t.Points != nil {
			p = *t.Points
		}
		sum.PointsByStatus[t.Status] += p
		k := t.Status + "\x1f" + t.StatusLabel
		if i, ok := idx[k]; ok {
			sum.ByStatus[i].Points += p
		} else {
			idx[k] = len(sum.ByStatus)
			sum.ByStatus = append(sum.ByStatus, StatusPoints{t.Status, t.StatusLabel, t.StatusColor, t.Category, p})
		}
		if workflow.IsClosed(t.Category) {
			continue
		}
		sum.Open++
		sum.Remaining += p
		proj := t.Project
		if proj == "" {
			proj = "—"
		}
		sum.PointsByProject[proj] += p
		if t.Points == nil && t.Subtasks == nil {
			sum.Unestimated++
		}
	}
	catPos := map[string]int{}
	for i, c := range workflow.Categories {
		catPos[c.Key] = i
	}
	sort.SliceStable(sum.ByStatus, func(i, j int) bool {
		return catPos[sum.ByStatus[i].Category] < catPos[sum.ByStatus[j].Category]
	})
	return sum
}
