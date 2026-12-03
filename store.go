package main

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

	_ "modernc.org/sqlite"
)

// Статусы. Порядок значим: так идут колонки и кнопки.
var statuses = []string{"todo", "in_progress", "blocked", "waiting_owner", "waiting_device", "done", "cancelled"}

var statusLabels = map[string]string{
	"todo":           "Бэклог",
	"in_progress":    "В работе",
	"blocked":        "Заблокирована",
	"waiting_owner":  "Ждёт владельца",
	"waiting_device": "Ждёт устройства",
	"done":           "Готово",
	"cancelled":      "Отменена",
}

// Доска показывает только активное; todo — это бэклог, у него своя страница.
var boardStatuses = []string{"in_progress", "blocked", "waiting_owner", "waiting_device", "done"}

// Допустимые оценки в story points — ряд Фибоначчи, как на покер-планировании.
var pointScale = []int{1, 2, 3, 5, 8, 13}

const (
	owner      = "владелец"
	timeLayout = "2006-01-02T15:04:05.000Z"
	dateLayout = "2006-01-02"
)

func closed(status string) bool { return status == "done" || status == "cancelled" }

func validStatus(s string) bool {
	_, ok := statusLabels[s]
	return ok
}

// ErrNotFound и ErrInvalid различают 404 и 400 в REST и понятный текст в MCP.
var (
	ErrNotFound = errors.New("задача не найдена")
	ErrInvalid  = errors.New("неверный запрос")
)

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// Task — задача в том виде, в каком её видят REST, MCP и шаблоны.
// Поля после Rank вычисляются при чтении и в базе не лежат.
type Task struct {
	ID          int64    `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Status      string   `json:"status"`
	Project     string   `json:"project"`
	Priority    int      `json:"priority"` // 0 = P0 (критично) … 3 = P3 (низкий)
	Assignee    string   `json:"assignee"`
	Refs        string   `json:"refs"` // ветки, коммиты, пути к докам — свободный текст
	Tags        []string `json:"tags"`
	Due         string   `json:"due,omitempty"`            // YYYY-MM-DD
	Points      *int     `json:"estimate,omitempty"`       // story points
	Hours       *float64 `json:"estimate_hours,omitempty"` // необязательная оценка в часах
	Value       *int     `json:"value,omitempty"`          // ценность 1–5
	Rank        string   `json:"rank"`
	CreatedAt   string   `json:"created_at"`
	UpdatedAt   string   `json:"updated_at"`
	DoneAt      string   `json:"done_at,omitempty"`

	PriorityLabel string   `json:"priority_label"`
	Score         *float64 `json:"score,omitempty"` // value / estimate — подсказка, не порядок
	Overdue       bool     `json:"overdue,omitempty"`
	OpenBlockers  []int64  `json:"open_blockers,omitempty"`
	Parent        int64    `json:"parent,omitempty"`
	Subtasks      *Rollup  `json:"subtasks_summary,omitempty"`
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
type Ref struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Priority int    `json:"priority"`
	Points   *int   `json:"estimate,omitempty"`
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
	ID     int64  `json:"id"`
	Kind   string `json:"kind"` // comment | event
	Author string `json:"author"`
	Text   string `json:"text"`
	At     string `json:"at"`
}

type TaskDetail struct {
	Task
	Relations Relations `json:"relations"`
	Log       []Entry   `json:"log"`
}

type Store struct {
	db *sql.DB
	// mu сериализует запись: проверка цикла и вставка связи должны видеть одно
	// и то же состояние, а соединение у нас всё равно одно.
	mu           sync.Mutex
	now          func() time.Time
	archiveAfter time.Duration
}

func OpenStore(path string, archiveAfter time.Duration) (*Store, error) {
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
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
	s := &Store{db: db, now: time.Now, archiveAfter: archiveAfter}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, fmt.Errorf("миграция: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

// migrations применяются по порядку; номер применённой лежит в user_version.
// Править уже выпущенную миграцию нельзя — только дописывать новую.
var migrations = []string{
	`CREATE TABLE tasks (
		id          INTEGER PRIMARY KEY,
		title       TEXT NOT NULL,
		description TEXT NOT NULL DEFAULT '',
		status      TEXT NOT NULL DEFAULT 'todo',
		project     TEXT NOT NULL DEFAULT '',
		priority    INTEGER NOT NULL DEFAULT 2,
		assignee    TEXT NOT NULL DEFAULT '',
		refs        TEXT NOT NULL DEFAULT '',
		due         TEXT,
		points      INTEGER,
		hours       REAL,
		value       INTEGER,
		rank        TEXT NOT NULL UNIQUE,
		search      TEXT NOT NULL DEFAULT '',
		created_at  TEXT NOT NULL,
		updated_at  TEXT NOT NULL,
		done_at     TEXT
	);
	CREATE INDEX tasks_status ON tasks(status);
	CREATE TABLE task_tags (
		task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		tag     TEXT NOT NULL,
		PRIMARY KEY (task_id, tag)
	);
	CREATE TABLE task_links (
		id         INTEGER PRIMARY KEY,
		kind       TEXT NOT NULL,
		src        INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		dst        INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		created_at TEXT NOT NULL,
		UNIQUE (kind, src, dst),
		CHECK (src <> dst)
	);
	CREATE UNIQUE INDEX task_links_one_parent ON task_links(dst) WHERE kind = 'parent';
	CREATE INDEX task_links_dst ON task_links(dst, kind);
	CREATE TABLE entries (
		id      INTEGER PRIMARY KEY,
		task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		kind    TEXT NOT NULL,
		author  TEXT NOT NULL,
		text    TEXT NOT NULL,
		at      TEXT NOT NULL
	);
	CREATE INDEX entries_task ON entries(task_id, id);`,
}

func (s *Store) migrate() error {
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	for i := v; i < len(migrations); i++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("№%d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) stamp() string { return s.now().UTC().Format(timeLayout) }

// ---------- нормализация полей ----------

// ParsePriority принимает P0–P3, 0–3 и старые low/normal/high/critical.
func ParsePriority(v string) (int, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "p0", "0", "critical", "критично", "критичный":
		return 0, nil
	case "p1", "1", "high", "высокий":
		return 1, nil
	case "p2", "2", "normal", "", "обычный":
		return 2, nil
	case "p3", "3", "low", "низкий":
		return 3, nil
	}
	return 0, invalid("приоритет %q: ожидается P0, P1, P2 или P3", v)
}

func priorityLabel(p int) string { return "P" + strconv.Itoa(p) }

func normAssignee(a string) string {
	a = strings.TrimSpace(a)
	switch strings.ToLower(a) {
	case "owner", "владелец", "me":
		return owner
	}
	return a
}

func normTags(tags []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range tags {
		for _, p := range strings.Split(t, ",") {
			p = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(p), "#")))
			if p != "" && !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	sort.Strings(out)
	return out
}

func checkPoints(p int) error {
	for _, v := range pointScale {
		if p == v {
			return nil
		}
	}
	return invalid("оценка %d SP: допустимы 1, 2, 3, 5, 8, 13", p)
}

func checkDue(d string) error {
	if d == "" {
		return nil
	}
	if _, err := time.Parse(dateLayout, d); err != nil {
		return invalid("срок %q: ожидается YYYY-MM-DD", d)
	}
	return nil
}

func searchText(title, desc, refs, project string) string {
	return strings.ToLower(title + "\n" + desc + "\n" + refs + "\n" + project)
}

// ---------- создание ----------

// NewTask — то, что можно задать при создании. Пустой статус — бэклог (todo).
type NewTask struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Status      string   `json:"status"`
	Project     string   `json:"project"`
	Priority    string   `json:"priority"`
	Assignee    string   `json:"assignee"`
	Refs        string   `json:"refs"`
	Tags        []string `json:"tags"`
	Due         string   `json:"due"`
	Points      *int     `json:"estimate"`
	Hours       *float64 `json:"estimate_hours"`
	Value       *int     `json:"value"`
	Author      string   `json:"author"`
}

func (s *Store) Create(ctx context.Context, n NewTask) (*Task, error) {
	n.Title = strings.TrimSpace(n.Title)
	if n.Title == "" {
		return nil, invalid("пустой заголовок")
	}
	if n.Status == "" {
		n.Status = "todo"
	}
	if !validStatus(n.Status) {
		return nil, invalid("статус %q", n.Status)
	}
	prio, err := ParsePriority(n.Priority)
	if err != nil {
		return nil, err
	}
	if err := checkDue(n.Due); err != nil {
		return nil, err
	}
	if n.Points != nil && *n.Points == 0 {
		n.Points = nil
	}
	if n.Points != nil {
		if err := checkPoints(*n.Points); err != nil {
			return nil, err
		}
	}
	if n.Hours != nil && *n.Hours <= 0 {
		n.Hours = nil
	}
	if n.Value != nil && *n.Value == 0 {
		n.Value = nil
	}
	if n.Value != nil && (*n.Value < 1 || *n.Value > 5) {
		return nil, invalid("ценность %d: ожидается 1–5", *n.Value)
	}
	author := authorOr(n.Author)

	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// Новая задача встаёт в конец бэклога.
	var last sql.NullString
	if err := tx.QueryRow(`SELECT MAX(rank) FROM tasks`).Scan(&last); err != nil {
		return nil, err
	}
	rank := rankBetween(last.String, "")
	now := s.stamp()
	var doneAt any
	if closed(n.Status) {
		doneAt = now
	}
	var due any
	if n.Due != "" {
		due = n.Due
	}
	res, err := tx.Exec(`INSERT INTO tasks
		(title, description, status, project, priority, assignee, refs, due, points, hours, value, rank, search, created_at, updated_at, done_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		n.Title, n.Description, n.Status, strings.TrimSpace(n.Project), prio, normAssignee(n.Assignee),
		n.Refs, due, n.Points, n.Hours, n.Value, rank,
		searchText(n.Title, n.Description, n.Refs, n.Project), now, now, doneAt)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	for _, t := range normTags(n.Tags) {
		if _, err := tx.Exec(`INSERT INTO task_tags(task_id, tag) VALUES (?,?)`, id, t); err != nil {
			return nil, err
		}
	}
	msg := "Создана, статус: " + statusLabels[n.Status]
	if n.Points != nil {
		msg += fmt.Sprintf(", оценка %d SP", *n.Points)
	}
	if err := s.logTx(tx, id, "event", author, msg); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

func authorOr(a string) string {
	a = strings.TrimSpace(a)
	if a == "" {
		return "api"
	}
	if strings.EqualFold(a, "owner") {
		return owner
	}
	return a
}

func (s *Store) logTx(tx *sql.Tx, id int64, kind, author, text string) error {
	_, err := tx.Exec(`INSERT INTO entries(task_id, kind, author, text, at) VALUES (?,?,?,?,?)`,
		id, kind, author, text, s.stamp())
	return err
}

// ---------- чтение ----------

const taskCols = `t.id, t.title, t.description, t.status, t.project, t.priority, t.assignee, t.refs,
	t.due, t.points, t.hours, t.value, t.rank, t.created_at, t.updated_at, t.done_at`

type scanner interface{ Scan(dest ...any) error }

func scanTask(r scanner) (*Task, error) {
	var t Task
	var due, doneAt sql.NullString
	var points, value sql.NullInt64
	var hours sql.NullFloat64
	if err := r.Scan(&t.ID, &t.Title, &t.Description, &t.Status, &t.Project, &t.Priority, &t.Assignee, &t.Refs,
		&due, &points, &hours, &value, &t.Rank, &t.CreatedAt, &t.UpdatedAt, &doneAt); err != nil {
		return nil, err
	}
	t.Due, t.DoneAt = due.String, doneAt.String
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
	return &t, nil
}

// decorate дописывает вычисляемые поля: теги, открытые блокеры, родителя,
// сводку подзадач, просрочку и score. База маленькая (личная доска), поэтому
// связи читаются целиком одним проходом, а не запросом на задачу.
func (s *Store) decorate(ctx context.Context, tasks []*Task) error {
	if len(tasks) == 0 {
		return nil
	}
	byID := map[int64]*Task{}
	for _, t := range tasks {
		byID[t.ID] = t
		t.Tags = []string{}
		t.PriorityLabel = priorityLabel(t.Priority)
		if t.Value != nil && t.Points != nil && *t.Points > 0 {
			sc := float64(*t.Value) / float64(*t.Points)
			sc = float64(int(sc*100+0.5)) / 100
			t.Score = &sc
		}
		if t.Due != "" && !closed(t.Status) && t.Due < s.now().Format(dateLayout) {
			t.Overdue = true
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT task_id, tag FROM task_tags ORDER BY tag`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var tag string
		if err := rows.Scan(&id, &tag); err != nil {
			rows.Close()
			return err
		}
		if t := byID[id]; t != nil {
			t.Tags = append(t.Tags, tag)
		}
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx, `SELECT l.kind, l.src, l.dst, o.status, o.points
		FROM task_links l JOIN tasks o ON o.id = CASE l.kind WHEN 'blocks' THEN l.src ELSE l.dst END
		WHERE l.kind IN ('blocks', 'parent') ORDER BY l.src`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, st string
		var src, dst int64
		var pts sql.NullInt64
		if err := rows.Scan(&kind, &src, &dst, &st, &pts); err != nil {
			return err
		}
		switch kind {
		case "blocks": // o — блокер src; интересует блокируемая dst
			if t := byID[dst]; t != nil && !closed(st) {
				t.OpenBlockers = append(t.OpenBlockers, src)
			}
		case "parent": // o — подзадача dst
			if t := byID[dst]; t != nil {
				t.Parent = src
			}
			if t := byID[src]; t != nil && st != "cancelled" {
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
				if st == "done" {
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
	t, err := scanTask(s.db.QueryRowContext(ctx, `SELECT `+taskCols+` FROM tasks t WHERE t.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: #%d", ErrNotFound, id)
	}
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
	}, Log: []Entry{}}
	rows, err := s.db.QueryContext(ctx, `SELECT l.kind, l.src = ?, o.id, o.title, o.status, o.priority, o.points
		FROM task_links l JOIN tasks o ON o.id = CASE WHEN l.src = ? THEN l.dst ELSE l.src END
		WHERE l.src = ? OR l.dst = ? ORDER BY o.rank`, id, id, id, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var kind string
		var outgoing bool
		var r Ref
		var pts sql.NullInt64
		if err := rows.Scan(&kind, &outgoing, &r.ID, &r.Title, &r.Status, &r.Priority, &pts); err != nil {
			rows.Close()
			return nil, err
		}
		if pts.Valid {
			p := int(pts.Int64)
			r.Points = &p
		}
		rel := &d.Relations
		switch {
		case kind == "blocks" && outgoing:
			rel.Blocks = append(rel.Blocks, r)
		case kind == "blocks":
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
	rows, err = s.db.QueryContext(ctx, `SELECT id, kind, author, text, at FROM entries WHERE task_id = ? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.ID, &e.Kind, &e.Author, &e.Text, &e.At); err != nil {
			return nil, err
		}
		d.Log = append(d.Log, e)
	}
	return d, rows.Err()
}

// Filter — фильтры списка. Пустые поля не фильтруют.
type Filter struct {
	Status          []string // несколько через запятую в REST
	Project         string
	Tag             string
	Q               string // поиск по заголовку, описанию, ссылкам; "#12" или "12" ищет и по номеру
	Assignee        string // "mine" — владелец, "agents" — любой не-владелец, иначе точное имя, "none" — без исполнителя
	Priority        *int
	Blocked         bool  // статус blocked ИЛИ есть открытые блокеры — всё, что стоит
	HasOpenBlockers bool  // только по связям blocks
	Parent          int64 // прямые подзадачи
	DueBefore       string
	Unestimated     bool
	Backlog         bool   // todo в порядке ранга
	IncludeArchived bool   // done/cancelled старше archiveAfter
	Sort            string // rank | priority | updated | score | due | created
	Limit           int
}

const openBlockerSQL = `EXISTS (SELECT 1 FROM task_links l JOIN tasks b ON b.id = l.src
	WHERE l.kind = 'blocks' AND l.dst = t.id AND b.status NOT IN ('done', 'cancelled'))`

func (s *Store) List(ctx context.Context, f Filter) ([]*Task, error) {
	var where []string
	var args []any
	if f.Backlog {
		f.Status = []string{"todo"}
		if f.Sort == "" {
			f.Sort = "rank"
		}
	}
	if len(f.Status) > 0 {
		ph := make([]string, len(f.Status))
		for i, st := range f.Status {
			if !validStatus(st) {
				return nil, invalid("статус %q", st)
			}
			ph[i] = "?"
			args = append(args, st)
		}
		where = append(where, "t.status IN ("+strings.Join(ph, ",")+")")
	}
	if f.Project != "" {
		where = append(where, "t.project = ?")
		args = append(args, f.Project)
	}
	if f.Tag != "" {
		where = append(where, "EXISTS (SELECT 1 FROM task_tags g WHERE g.task_id = t.id AND g.tag = ?)")
		args = append(args, strings.ToLower(strings.TrimPrefix(f.Tag, "#")))
	}
	if q := strings.TrimSpace(f.Q); q != "" {
		cond := "t.search LIKE ? ESCAPE '\\'"
		args = append(args, "%"+likeEscape(strings.ToLower(q))+"%")
		if n, err := strconv.ParseInt(strings.TrimPrefix(q, "#"), 10, 64); err == nil {
			cond += " OR t.id = ?"
			args = append(args, n)
		}
		where = append(where, "("+cond+")")
	}
	switch a := strings.TrimSpace(f.Assignee); a {
	case "":
	case "mine":
		where = append(where, "t.assignee = ?")
		args = append(args, owner)
	case "agents":
		where = append(where, "t.assignee <> '' AND t.assignee <> ?")
		args = append(args, owner)
	case "none":
		where = append(where, "t.assignee = ''")
	default:
		where = append(where, "t.assignee = ?")
		args = append(args, normAssignee(a))
	}
	if f.Priority != nil {
		where = append(where, "t.priority = ?")
		args = append(args, *f.Priority)
	}
	if f.Blocked {
		where = append(where, "(t.status = 'blocked' OR "+openBlockerSQL+")")
	}
	if f.HasOpenBlockers {
		where = append(where, openBlockerSQL)
	}
	if f.Parent != 0 {
		where = append(where, "EXISTS (SELECT 1 FROM task_links p WHERE p.kind = 'parent' AND p.src = ? AND p.dst = t.id)")
		args = append(args, f.Parent)
	}
	if f.DueBefore != "" {
		if err := checkDue(f.DueBefore); err != nil {
			return nil, err
		}
		where = append(where, "t.due IS NOT NULL AND t.due < ?")
		args = append(args, f.DueBefore)
	}
	if f.Unestimated {
		// Эпик без своей оценки не «неоценён»: у него сумма подзадач.
		where = append(where, "t.points IS NULL AND NOT EXISTS (SELECT 1 FROM task_links e WHERE e.kind = 'parent' AND e.src = t.id)")
	}
	if !f.IncludeArchived && s.archiveAfter > 0 {
		where = append(where, "NOT (t.status IN ('done', 'cancelled') AND t.done_at < ?)")
		args = append(args, s.now().Add(-s.archiveAfter).UTC().Format(timeLayout))
	}
	q := `SELECT ` + taskCols + ` FROM tasks t`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	switch f.Sort {
	case "rank":
		q += " ORDER BY t.rank"
	case "", "priority":
		q += " ORDER BY t.priority, t.updated_at DESC"
	case "updated":
		q += " ORDER BY t.updated_at DESC"
	case "created":
		q += " ORDER BY t.id DESC"
	case "score":
		q += " ORDER BY (t.value IS NULL OR t.points IS NULL), CAST(t.value AS REAL) / t.points DESC, t.rank"
	case "due":
		q += " ORDER BY t.due IS NULL, t.due, t.priority"
	default:
		return nil, invalid("сортировка %q: rank, priority, updated, created, score, due", f.Sort)
	}
	if f.Limit > 0 {
		q += " LIMIT " + strconv.Itoa(f.Limit)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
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
	return out, s.decorate(ctx, out)
}

func likeEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// Projects и Tags — для выпадающих списков фильтров.
func (s *Store) Projects(ctx context.Context) ([]string, error) {
	return s.strings(ctx, `SELECT DISTINCT project FROM tasks WHERE project <> '' ORDER BY project`)
}

func (s *Store) Tags(ctx context.Context) ([]string, error) {
	return s.strings(ctx, `SELECT DISTINCT tag FROM task_tags ORDER BY tag`)
}

func (s *Store) Assignees(ctx context.Context) ([]string, error) {
	return s.strings(ctx, `SELECT DISTINCT assignee FROM tasks WHERE assignee <> '' ORDER BY assignee`)
}

func (s *Store) strings(ctx context.Context, q string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, q)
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

// ---------- изменение ----------

// Patch — частичное изменение. nil — поле не трогаем. Обнулить оценку,
// ценность или часы — 0; срок — пустая строка.
type Patch struct {
	Title       *string   `json:"title"`
	Description *string   `json:"description"`
	Status      *string   `json:"status"`
	Project     *string   `json:"project"`
	Priority    *string   `json:"priority"`
	Assignee    *string   `json:"assignee"`
	Refs        *string   `json:"refs"`
	Tags        *[]string `json:"tags"`
	Due         *string   `json:"due"`
	Points      *int      `json:"estimate"`
	Hours       *float64  `json:"estimate_hours"`
	Value       *int      `json:"value"`
	Author      string    `json:"author"`
	Comment     string    `json:"comment"` // ложится в журнал комментарием (причина блокировки и т. п.)
	Reason      string    `json:"reason"`  // приписывается к событиям изменения полей, например «оценка агента»
}

// UnmarshalJSON позволяет присылать priority числом и estimate/value строкой
// из форм — интерфейс и curl пишут как удобнее.
func (p *Patch) UnmarshalJSON(b []byte) error {
	type plain Patch
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	if v, ok := raw["priority"]; ok && len(v) > 0 && v[0] != '"' && string(v) != "null" {
		raw["priority"] = json.RawMessage(strconv.Quote(string(v)))
	}
	for _, k := range []string{"estimate", "value", "estimate_hours"} {
		if v, ok := raw[k]; ok && len(v) > 1 && v[0] == '"' {
			var str string
			json.Unmarshal(v, &str)
			if strings.TrimSpace(str) == "" {
				str = "0"
			}
			raw[k] = json.RawMessage(strings.TrimSpace(str))
		}
	}
	fixed, _ := json.Marshal(raw)
	var pp plain
	if err := json.Unmarshal(fixed, &pp); err != nil {
		return invalid("%v", err)
	}
	*p = Patch(pp)
	return nil
}

func optInt(p *int) string {
	if p == nil {
		return "—"
	}
	return strconv.Itoa(*p)
}

func optStr(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func (s *Store) Update(ctx context.Context, id int64, p Patch) (*Task, error) {
	author := authorOr(p.Author)
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	cur, err := scanTask(tx.QueryRow(`SELECT `+taskCols+` FROM tasks t WHERE t.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: #%d", ErrNotFound, id)
	}
	if err != nil {
		return nil, err
	}
	next := *cur
	var events []string
	suffix := ""
	if r := strings.TrimSpace(p.Reason); r != "" {
		suffix = " (" + r + ")"
	}
	change := func(field, from, to string) {
		events = append(events, fmt.Sprintf("%s: %s → %s%s", field, from, to, suffix))
	}

	if p.Title != nil {
		v := strings.TrimSpace(*p.Title)
		if v == "" {
			return nil, invalid("пустой заголовок")
		}
		if v != cur.Title {
			change("Заголовок", cur.Title, v)
			next.Title = v
		}
	}
	if p.Description != nil && *p.Description != cur.Description {
		events = append(events, "Описание изменено"+suffix)
		next.Description = *p.Description
	}
	if p.Project != nil && strings.TrimSpace(*p.Project) != cur.Project {
		v := strings.TrimSpace(*p.Project)
		change("Проект", optStr(cur.Project), optStr(v))
		next.Project = v
	}
	if p.Priority != nil {
		v, err := ParsePriority(*p.Priority)
		if err != nil {
			return nil, err
		}
		if v != cur.Priority {
			change("Приоритет", priorityLabel(cur.Priority), priorityLabel(v))
			next.Priority = v
		}
	}
	if p.Assignee != nil && normAssignee(*p.Assignee) != cur.Assignee {
		v := normAssignee(*p.Assignee)
		change("Исполнитель", optStr(cur.Assignee), optStr(v))
		next.Assignee = v
	}
	if p.Refs != nil && *p.Refs != cur.Refs {
		events = append(events, "Ссылки изменены"+suffix)
		next.Refs = *p.Refs
	}
	if p.Due != nil && strings.TrimSpace(*p.Due) != cur.Due {
		v := strings.TrimSpace(*p.Due)
		if err := checkDue(v); err != nil {
			return nil, err
		}
		change("Срок", optStr(cur.Due), optStr(v))
		next.Due = v
	}
	if p.Points != nil {
		var v *int
		if *p.Points != 0 {
			if err := checkPoints(*p.Points); err != nil {
				return nil, err
			}
			v = p.Points
		}
		if optInt(v) != optInt(cur.Points) {
			from, to := optInt(cur.Points), optInt(v)
			change("Оценка, SP", from, to)
			next.Points = v
		}
	}
	if p.Hours != nil {
		var v *float64
		if *p.Hours > 0 {
			v = p.Hours
		}
		f := func(h *float64) string {
			if h == nil {
				return "—"
			}
			return strconv.FormatFloat(*h, 'f', -1, 64)
		}
		if f(v) != f(cur.Hours) {
			change("Оценка, ч", f(cur.Hours), f(v))
			next.Hours = v
		}
	}
	if p.Value != nil {
		var v *int
		if *p.Value != 0 {
			if *p.Value < 1 || *p.Value > 5 {
				return nil, invalid("ценность %d: ожидается 1–5", *p.Value)
			}
			v = p.Value
		}
		if optInt(v) != optInt(cur.Value) {
			change("Ценность", optInt(cur.Value), optInt(v))
			next.Value = v
		}
	}
	var newTags []string
	tagsChanged := false
	if p.Tags != nil {
		newTags = normTags(*p.Tags)
		var old []string
		rows, err := tx.Query(`SELECT tag FROM task_tags WHERE task_id = ? ORDER BY tag`, id)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var t string
			rows.Scan(&t)
			old = append(old, t)
		}
		rows.Close()
		if strings.Join(old, ",") != strings.Join(newTags, ",") {
			tagsChanged = true
			change("Теги", optStr(strings.Join(old, ", ")), optStr(strings.Join(newTags, ", ")))
		}
	}
	statusChanged := false
	if p.Status != nil && *p.Status != cur.Status {
		if !validStatus(*p.Status) {
			return nil, invalid("статус %q: допустимы %s", *p.Status, strings.Join(statuses, ", "))
		}
		statusChanged = true
		next.Status = *p.Status
		change("Статус", statusLabels[cur.Status], statusLabels[next.Status])
		switch {
		case closed(next.Status) && !closed(cur.Status):
			next.DoneAt = s.stamp()
		case !closed(next.Status):
			next.DoneAt = ""
		}
	}

	comment := strings.TrimSpace(p.Comment)
	if len(events) == 0 && comment == "" {
		tx.Rollback()         // соединение одно: Get ниже иначе ждал бы его вечно
		return s.Get(ctx, id) // ничего не поменялось — и в журнал писать нечего
	}
	if len(events) > 0 {
		var due, doneAt any
		if next.Due != "" {
			due = next.Due
		}
		if next.DoneAt != "" {
			doneAt = next.DoneAt
		}
		if _, err := tx.Exec(`UPDATE tasks SET title=?, description=?, status=?, project=?, priority=?, assignee=?, refs=?,
			due=?, points=?, hours=?, value=?, search=?, updated_at=?, done_at=? WHERE id=?`,
			next.Title, next.Description, next.Status, next.Project, next.Priority, next.Assignee, next.Refs,
			due, next.Points, next.Hours, next.Value, searchText(next.Title, next.Description, next.Refs, next.Project),
			s.stamp(), doneAt, id); err != nil {
			return nil, err
		}
		if tagsChanged {
			if _, err := tx.Exec(`DELETE FROM task_tags WHERE task_id = ?`, id); err != nil {
				return nil, err
			}
			for _, t := range newTags {
				if _, err := tx.Exec(`INSERT INTO task_tags(task_id, tag) VALUES (?,?)`, id, t); err != nil {
					return nil, err
				}
			}
		}
		for _, e := range events {
			if err := s.logTx(tx, id, "event", author, e); err != nil {
				return nil, err
			}
		}
	} else {
		if _, err := tx.Exec(`UPDATE tasks SET updated_at = ? WHERE id = ?`, s.stamp(), id); err != nil {
			return nil, err
		}
	}
	if comment != "" {
		if err := s.logTx(tx, id, "comment", author, comment); err != nil {
			return nil, err
		}
	}
	if statusChanged && closed(next.Status) != closed(cur.Status) {
		if err := s.blockerChanged(tx, id, closed(next.Status), author); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

// blockerChanged пишет событие задачам, которые блокирует id, когда тот
// закрылся или снова открылся. Статус блокируемой не трогаем: «блокеры сняты»
// ещё не значит «можно работать», решает исполнитель.
func (s *Store) blockerChanged(tx *sql.Tx, id int64, nowClosed bool, author string) error {
	rows, err := tx.Query(`SELECT dst FROM task_links WHERE kind = 'blocks' AND src = ?`, id)
	if err != nil {
		return err
	}
	var blocked []int64
	for rows.Next() {
		var d int64
		rows.Scan(&d)
		blocked = append(blocked, d)
	}
	rows.Close()
	for _, d := range blocked {
		open, err := openBlockersTx(tx, d)
		if err != nil {
			return err
		}
		var msg string
		switch {
		case nowClosed && len(open) == 0:
			msg = fmt.Sprintf("Блокеров не осталось: последний, #%d, закрыт. Статус не менялся — переведите сами.", id)
		case nowClosed:
			msg = fmt.Sprintf("Блокер #%d закрыт; ещё открыты: %s", id, hashList(open))
		default:
			msg = fmt.Sprintf("Блокер #%d снова открыт", id)
		}
		if err := s.logTx(tx, d, "event", author, msg); err != nil {
			return err
		}
	}
	return nil
}

func openBlockersTx(tx *sql.Tx, id int64) ([]int64, error) {
	rows, err := tx.Query(`SELECT l.src FROM task_links l JOIN tasks b ON b.id = l.src
		WHERE l.kind = 'blocks' AND l.dst = ? AND b.status NOT IN ('done', 'cancelled') ORDER BY l.src`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var v int64
		rows.Scan(&v)
		out = append(out, v)
	}
	return out, rows.Err()
}

func hashList(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = "#" + strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ", ")
}

func (s *Store) Comment(ctx context.Context, id int64, author, text string) (*Entry, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, invalid("пустой комментарий")
	}
	author = authorOr(author)
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE tasks SET updated_at = ? WHERE id = ?`, s.stamp(), id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, fmt.Errorf("%w: #%d", ErrNotFound, id)
	}
	e := Entry{Kind: "comment", Author: author, Text: text, At: s.stamp()}
	r, err := tx.Exec(`INSERT INTO entries(task_id, kind, author, text, at) VALUES (?,?,?,?,?)`, id, e.Kind, e.Author, e.Text, e.At)
	if err != nil {
		return nil, err
	}
	e.ID, _ = r.LastInsertId()
	return &e, tx.Commit()
}

// ---------- ранг ----------

// Move ставит задачу перед before или после after (ровно одно из двух).
// Пишется одна строка: новый ранг — середина между соседями.
func (s *Store) Move(ctx context.Context, id, before, after int64, author string) (*Task, error) {
	if (before == 0) == (after == 0) {
		return nil, invalid("нужно ровно одно: before или after")
	}
	target := before + after
	if target == id {
		return nil, invalid("нельзя поставить задачу относительно самой себя")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM tasks WHERE id = ?`, id).Scan(&exists); err != nil {
		return nil, err
	}
	if exists == 0 {
		return nil, fmt.Errorf("%w: #%d", ErrNotFound, id)
	}
	var tr string
	if err := tx.QueryRow(`SELECT rank FROM tasks WHERE id = ?`, target).Scan(&tr); errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: #%d", ErrNotFound, target)
	} else if err != nil {
		return nil, err
	}
	var nb sql.NullString
	var rank, msg string
	if before != 0 {
		if err := tx.QueryRow(`SELECT MAX(rank) FROM tasks WHERE rank < ? AND id <> ?`, tr, id).Scan(&nb); err != nil {
			return nil, err
		}
		rank = rankBetween(nb.String, tr)
		msg = fmt.Sprintf("Бэклог: перемещена перед #%d", target)
	} else {
		if err := tx.QueryRow(`SELECT MIN(rank) FROM tasks WHERE rank > ? AND id <> ?`, tr, id).Scan(&nb); err != nil {
			return nil, err
		}
		rank = rankBetween(tr, nb.String)
		msg = fmt.Sprintf("Бэклог: перемещена после #%d", target)
	}
	if _, err := tx.Exec(`UPDATE tasks SET rank = ?, updated_at = ? WHERE id = ?`, rank, s.stamp(), id); err != nil {
		return nil, err
	}
	if err := s.logTx(tx, id, "event", authorOr(author), msg); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

// ---------- сводка ----------

type Summary struct {
	PointsByStatus  map[string]int `json:"points_by_status"`
	PointsByProject map[string]int `json:"open_points_by_project"`
	Remaining       int            `json:"remaining_points"` // всё незакрытое
	Unestimated     int            `json:"unestimated_open"`
	Open            int            `json:"open_tasks"`
}

// Summary — итоги для шапки бэклога: очки по статусам (без архива) и по
// проектам (только незакрытое), остаток работы и сколько не оценено.
func (s *Store) Summary(ctx context.Context) (*Summary, error) {
	tasks, err := s.List(ctx, Filter{})
	if err != nil {
		return nil, err
	}
	sum := &Summary{PointsByStatus: map[string]int{}, PointsByProject: map[string]int{}}
	for _, t := range tasks {
		p := 0
		if t.Points != nil {
			p = *t.Points
		}
		sum.PointsByStatus[t.Status] += p
		if closed(t.Status) {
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
	return sum, nil
}
