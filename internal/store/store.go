package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
	_ "modernc.org/sqlite"
)

// Статусов здесь нет: их задаёт процесс проекта (workflow.go). Логика доски
// идёт по категории статуса.

// Допустимые оценки в story points — ряд Фибоначчи, как на покер-планировании.
var PointScale = []int{1, 2, 3, 5, 8, 13}

const (
	Owner      = "владелец"
	TimeLayout = "2006-01-02T15:04:05.000Z"
	DateLayout = "2006-01-02"

	// Пределы длины: заголовок — в символах, тексты — в байтах. Те же числа
	// стоят в CHECK таблицы tasks, так что обойти их мимо кода нельзя.
	maxTitle = 200
	MaxText  = 64 << 10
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
	return 0, i18n.Invalid("err.task.priority", v)
}

func PriorityLabel(p int) string { return "P" + strconv.Itoa(p) }

func NormAssignee(a string) string {
	a = strings.TrimSpace(a)
	switch strings.ToLower(a) {
	case "owner", "владелец", "me":
		return Owner
	}
	return a
}

func NormTags(tags []string) []string {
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
	for _, v := range PointScale {
		if p == v {
			return nil
		}
	}
	return i18n.Invalid("err.task.estimate", p)
}

func checkDue(d string) error { return checkDate(i18n.Key("err.w.due"), d) }

func checkDate(what i18n.K, d string) error {
	if d == "" {
		return nil
	}
	if _, err := time.Parse(DateLayout, d); err != nil {
		return i18n.Invalid("err.task.date", what, d)
	}
	return nil
}

// checkSpan — начало не позже срока.
func checkSpan(start, due string) error {
	if start != "" && due != "" && start > due {
		return i18n.Invalid("err.task.start_after_due", start, due)
	}
	return nil
}

func searchText(title, desc, refs, project string) string {
	return strings.ToLower(title + "\n" + desc + "\n" + refs + "\n" + project)
}

// NewTask — то, что можно задать при создании. Parent и BlockedBy создаются той же
// транзакцией: неверный номер — и задачи нет вовсе, а не задача без связи.
type NewTask struct {
	Type        string   `json:"type"`        // пусто — task, а с родителем: в эпике task, иначе subtask
	FixVersion  string   `json:"fix_version"` // номер или имя версии проекта
	Sprint      string   `json:"sprint"`      // номер, имя или active
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Status      string   `json:"status"`
	Project     string   `json:"project"`
	Priority    string   `json:"priority"`
	Assignee    string   `json:"assignee"`
	Refs        string   `json:"refs"`
	Tags        []string `json:"tags"`
	Due         string   `json:"due"`
	Start       string   `json:"start_date"`
	Points      *int     `json:"estimate"`
	Hours       *float64 `json:"estimate_hours"`
	Value       *int     `json:"value"`
	Author      string   `json:"author"`
	Parent      int64    `json:"parent"`
	BlockedBy   []int64  `json:"blocked_by"`
	// CreateLabels — завести метки, которых ещё нет; без него неизвестная
	// метка — отказ со списком существующих.
	CreateLabels bool `json:"create_labels"`
	AckWarnings  bool `json:"ack_warnings"`
	warned       *[]string
}

// checkTitle и checkText — пределы длины (те же, что в CHECK таблицы).
func checkTitle(t string) error {
	if t == "" {
		return i18n.Invalid("err.task.empty_title")
	}
	if n := utf8.RuneCountInString(t); n > maxTitle {
		return i18n.Invalid("err.task.title_long", n, maxTitle)
	}
	if strings.ContainsRune(t, '') {
		return i18n.Invalid("err.task.title_reserved")
	}
	return nil
}

func checkText(field i18n.K, v string) error {
	if len(v) > MaxText {
		return i18n.Invalid("err.task.text_big", field, (len(v)+1023)/1024, MaxText>>10)
	}
	return nil
}

func (s *Store) Create(ctx context.Context, n NewTask) (*Task, error) {
	_, t, readErr, err := s.CreateRaw(ctx, n)
	if err == nil {
		err = readErr
	}
	return t, err
}

// CreateRaw — Create, который при ошибке перечитывания после записи отдаёт id: задача уже создана.
func (s *Store) CreateRaw(ctx context.Context, n NewTask) (id int64, t *Task, readErr, err error) {
	if err := requireWrite(ctx, n.Project); err != nil {
		return 0, nil, nil, err
	}
	var warned []string
	n.warned = &warned
	if n.Parent != 0 {
		if err := s.canWriteTask(ctx, n.Parent); err != nil {
			return 0, nil, nil, err
		}
	}
	if err := s.writeIDs(ctx, n.BlockedBy...); err != nil {
		return 0, nil, nil, err
	}
	err = s.Write(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = s.createTx(tx, n)
		return err
	})
	if err != nil {
		return 0, nil, nil, err
	}
	t, readErr = s.Get(ctx, id)
	if readErr != nil {
		return id, nil, readErr, nil
	}
	t.Warnings = warned
	return id, t, nil, nil
}

func (s *Store) createTx(tx *sql.Tx, n NewTask) (int64, error) {
	n.Title = strings.TrimSpace(n.Title)
	if err := checkTitle(n.Title); err != nil {
		return 0, err
	}
	if err := checkText(i18n.Key("err.w.description"), n.Description); err != nil {
		return 0, err
	}
	if err := checkText(i18n.Key("err.w.refs"), n.Refs); err != nil {
		return 0, err
	}
	n.Project = strings.TrimSpace(n.Project)
	if err := projectWritable(tx, n.Project); err != nil {
		return 0, err
	}
	w, err := workflowOf(tx, n.Project)
	if err != nil {
		return 0, err
	}
	if n.Status == "" {
		n.Status = w.InitialStatus().Key
	}
	st := w.Status(n.Status)
	if st == nil {
		return 0, w.UnknownStatusErr(n.Status)
	}
	// Новая задача — только в бэклог: иначе создание было бы переходом в
	// обход процесса («сразу готово»). Дальше — обычными переходами.
	if st.Category != "backlog" {
		return 0, i18n.Invalid("err.task.create_backlog",
			workflow.StatusNames(w.InitialStatuses()), st.Label, workflow.CategoryLabel(st.Category))
	}
	prio, err := ParsePriority(n.Priority)
	if err != nil {
		return 0, err
	}
	n.Start = strings.TrimSpace(n.Start)
	if err := checkDate(i18n.Key("err.w.start"), n.Start); err != nil {
		return 0, err
	}
	if err := checkSpan(n.Start, n.Due); err != nil {
		return 0, err
	}
	if err := checkDue(n.Due); err != nil {
		return 0, err
	}
	if n.Points != nil && *n.Points == 0 {
		n.Points = nil
	}
	if n.Points != nil {
		if err := checkPoints(*n.Points); err != nil {
			return 0, err
		}
	}
	if n.Hours != nil && *n.Hours <= 0 {
		n.Hours = nil
	}
	if n.Hours != nil {
		if err := checkHours(i18n.Key("err.w.estimate"), *n.Hours); err != nil {
			return 0, err
		}
	}
	if n.Value != nil && *n.Value == 0 {
		n.Value = nil
	}
	if n.Value != nil && (*n.Value < 1 || *n.Value > 5) {
		return 0, i18n.Invalid("err.task.value", *n.Value)
	}
	author := authorOr(n.Author)
	typ, err := NormType(n.Type)
	if err != nil {
		return 0, err
	}
	if typ == "" {
		if typ, err = defaultChildType(tx, n.Parent); err != nil {
			return 0, err
		}
	}
	seq, err := nextSeq(tx, n.Project)
	if err != nil {
		return 0, err
	}
	fixv, err := resolveVersion(tx, n.Project, n.FixVersion)
	if err != nil {
		return 0, err
	}
	if err := openVersion(tx, fixv); err != nil {
		return 0, err
	}
	spr, err := resolveSprint(tx, n.Sprint)
	if err != nil {
		return 0, err
	}
	// Заведённая сразу в спринт — как взятая в него из бэклога: To Do.
	var statusWhy Paren
	if spr != nil {
		to, err := SprintMoveStatus(w, &Task{Status: st.Key, Category: st.Category}, spr)
		if err != nil {
			return 0, err
		}
		if to != "" {
			n.Status, st, statusWhy = to, w.Status(to), Paren{i18n.Key("ev.why_sprint")}
		}
	}
	// Создание сразу в спринт — выход из Backlog: у новой задачи нет отметок, DoR проверяется как на переходе.
	var checkEvents []i18n.M
	if st.Category != "backlog" {
		if checkEvents, err = checkTransition(tx, n.AckWarnings, n.warned, n.Project, "{}", "backlog", st.Category, i18n.Key("err.rules.new_issue")); err != nil {
			return 0, err
		}
	}

	// Новая задача встаёт в конец бэклога.
	var last sql.NullString
	if err := tx.QueryRow(`SELECT MAX(rank) FROM tasks`).Scan(&last); err != nil {
		return 0, err
	}
	rank := rankAfter(last.String)
	now := s.Stamp()
	var doneAt any
	if workflow.IsClosed(st.Category) {
		doneAt = now
	}
	var due any
	if n.Due != "" {
		due = n.Due
	}
	var start any
	if n.Start != "" {
		start = n.Start
	}
	res, err := InsertID(tx, `INSERT INTO tasks
		(title, description, status, project, priority, assignee, refs, due, points, hours, value, rank, search, created_at, updated_at, done_at, type, seq, fix_version, sprint, start_date)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		n.Title, n.Description, n.Status, s.Dialect.noProject(n.Project), prio, NormAssignee(n.Assignee),
		n.Refs, due, n.Points, n.Hours, n.Value, rank,
		searchText(n.Title, n.Description, n.Refs, n.Project), now, now, doneAt, typ, seq, fixv, spr, start)
	if err != nil {
		return 0, err
	}
	id := res
	tags := NormTags(n.Tags)
	if err := s.ensureLabels(tx, tags, n.CreateLabels, author); err != nil {
		return 0, err
	}
	for _, t := range tags {
		if _, err := tx.Exec(`INSERT INTO task_tags(task_id, tag) VALUES (?,?)`, id, t); err != nil {
			return 0, err
		}
	}
	msg := ev("ev.created", Typ(typ), stOf(w, st), statusWhy)
	if n.Points != nil {
		msg = ev("ev.created_sp", Typ(typ), stOf(w, st), statusWhy, *n.Points)
	}
	eid, err := s.logIDTx(tx, id, author, msg)
	if err != nil {
		return 0, err
	}
	if err := s.mentionTx(tx, id, eid, author, n.Description, ""); err != nil {
		return 0, err
	}
	for _, e := range checkEvents {
		if err := s.logTx(tx, id, author, e); err != nil {
			return 0, err
		}
	}
	if n.Parent != 0 {
		if err := s.linkTx(tx, id, "subtask_of", n.Parent, author); err != nil {
			return 0, err
		}
	}
	for _, b := range n.BlockedBy {
		if err := s.linkTx(tx, id, "blocked_by", b, author); err != nil {
			return 0, err
		}
	}
	if err := typeConflict(tx, id); err != nil {
		return 0, err
	}
	if len(rank) > rankMaxLen {
		if err := rebalanceTx(tx); err != nil {
			return 0, err
		}
	}
	return id, nil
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

// commentTx пишет комментарий; он будит упомянутых в нём.
func (s *Store) commentTx(tx *sql.Tx, id int64, author, text string) (int64, error) {
	eid, err := InsertID(tx, `INSERT INTO entries(task_id, kind, author, text, at) VALUES (?, 'comment', ?, ?, ?)`,
		id, author, text, s.Stamp())
	if err != nil {
		return 0, err
	}
	return eid, s.mentionTx(tx, id, eid, author, text, "")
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

// Patch — частичное изменение. nil — поле не трогаем. Обнулить оценку,
// ценность или часы — 0; срок — пустая строка.
type Patch struct {
	Type        *string   `json:"type"`
	FixVersion  *string   `json:"fix_version"`     // номер или имя версии проекта; "" или "none" — снять
	Sprint      *string   `json:"sprint"`          // номер, имя или active; "" или "backlog" — убрать из спринта
	Remaining   *float64  `json:"remaining_hours"` // остаток, ч; 0 — ничего не осталось; пустая строка — снять (считать от оценки)
	Title       *string   `json:"title"`
	Description *string   `json:"description"`
	Status      *string   `json:"status"`
	Project     *string   `json:"project"`
	Priority    *string   `json:"priority"`
	Assignee    *string   `json:"assignee"`
	Refs        *string   `json:"refs"`
	Tags        *[]string `json:"tags"`
	Due         *string   `json:"due"`
	Start       *string   `json:"start_date"` // YYYY-MM-DD, пустая строка — снять
	Points      *int      `json:"estimate"`
	Hours       *float64  `json:"estimate_hours"`
	Value       *int      `json:"value"`
	// Fields — отметки чеклистов: {"cf_dod": {"check": [id], "uncheck": [id]}}.
	Fields map[string]ChecklistOps `json:"fields"`
	// AckWarnings — подтверждение переходов с неотмеченными пунктами списков в режиме warn.
	AckWarnings bool `json:"ack_warnings"`
	// warned собирает принятые предупреждения: Update кладёт их в ответ, bulk — в итог пакета.
	warned  *[]string
	Author  string `json:"author"`
	Comment string `json:"comment"` // ложится в журнал комментарием (причина блокировки и т. п.)
	Reason  string `json:"reason"`  // приписывается к событиям изменения полей, например «оценка агента»
	// IfUpdatedAt — updated_at, который видел клиент: если задачу с тех пор меняли, правка
	// отклоняется (ErrConflict), а не затирает чужую запись.
	IfUpdatedAt string `json:"if_updated_at"`
	// LeaveStarted — отмена добавления в спринт: начатая задача выходит без смены статуса. Только
	// из PlanInput.Undo; в JSON не читается.
	LeaveStarted bool `json:"-"`
	// CreateLabels — завести метки, которых ещё нет (см. NewTask).
	CreateLabels bool `json:"create_labels"`
	// Parent — новый родитель (номер или ключ), "" — снять. Разбирается в
	// UnmarshalJSON: число, строка и null приходят как удобно.
	Parent *string `json:"-"`
}

// UnmarshalJSON позволяет присылать priority числом и estimate/value строкой
// из форм — интерфейс и curl пишут как удобнее.
func (p *Patch) UnmarshalJSON(b []byte) error {
	type plain Patch
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	parent := CoercePatch(raw)
	fixed, _ := json.Marshal(raw)
	var pp plain
	if err := StrictUnmarshal(fixed, &pp); err != nil {
		return err
	}
	*p = Patch(pp)
	p.Parent = parent
	return nil
}

func optID(p *int64) string {
	if p == nil {
		return "—"
	}
	return strconv.FormatInt(*p, 10)
}

func optInt(p *int) string {
	if p == nil {
		return "—"
	}
	return strconv.Itoa(*p)
}

func OptStr(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

func yesNo(b bool) i18n.K {
	if b {
		return i18n.Key("ev.v.yes")
	}
	return i18n.Key("ev.v.no")
}

// textChange — событие о смене длинного текста. Прежний текст остаётся в
// журнале целиком: журнал — единственное место, откуда его можно вернуть.
func textChange(field Fld, old string, reason Paren) i18n.M {
	if old == "" {
		return ev("ev.text_added", field, reason)
	}
	return ev("ev.text_changed", field, reason, old)
}

// stOf — статус процесса w для записи в журнал.
func stOf(w *workflow.Workflow, st *workflow.WStatus) St {
	return St{WF: w.ID, Key: st.Key, Lab: st.Label}
}

func (s *Store) Update(ctx context.Context, id int64, p Patch) (*Task, error) {
	_, t, readErr, err := s.UpdateSnap(ctx, id, p, false)
	if err == nil {
		err = readErr
	}
	return t, err
}

// UpdateWithBefore — Update, который отдаёт ещё и задачу «до», прочитанную в той же транзакции,
// что и правка. Ошибка перечитывания после записи не ошибка запроса: after == nil, err == nil.
func (s *Store) UpdateWithBefore(ctx context.Context, id int64, p Patch) (before, after *Task, err error) {
	before, after, _, err = s.UpdateSnap(ctx, id, p, true)
	return
}

// UpdateSnap — общий путь Update и UpdateWithBefore; snap читает задачу «до» в той же транзакции.
func (s *Store) UpdateSnap(ctx context.Context, id int64, p Patch, snap bool) (before, after *Task, readErr, err error) {
	if err := s.canWriteTask(ctx, id); err != nil {
		return nil, nil, nil, err
	}
	if err := s.checkPatchTargets(ctx, p); err != nil {
		return nil, nil, nil, err
	}
	var warned []string
	p.warned = &warned
	err = s.Write(ctx, func(tx *sql.Tx) error {
		if snap {
			b, err := getTx(tx, id)
			if err == nil {
				err = s.decorateIn(ctx, tx, []*Task{b})
			}
			if err != nil {
				return err
			}
			before = b
		}
		return s.updateTx(tx, id, p)
	})
	if err != nil {
		return nil, nil, nil, err
	}
	after, readErr = s.Get(ctx, id)
	if readErr == nil {
		after.Warnings = warned
	} else {
		after = nil
	}
	return before, after, readErr, nil
}

func (s *Store) updateTx(tx *sql.Tx, id int64, p Patch) error {
	author := authorOr(p.Author)
	cur, err := getTx(tx, id)
	if err != nil {
		return err
	}
	if p.IfUpdatedAt != "" && p.IfUpdatedAt != cur.UpdatedAt {
		var who string
		tx.QueryRow(`SELECT author FROM entries WHERE task_id = ? ORDER BY id DESC LIMIT 1`, id).Scan(&who)
		return i18n.Conflict("err.conflict.stale", id, OptStr(who), cur.UpdatedAt)
	}
	next := *cur
	var events []i18n.M
	descEvent := -1 // номер события о правке описания: к нему — упоминания
	var reason Paren
	if r := strings.TrimSpace(p.Reason); r != "" {
		reason = Paren{r}
	}
	change := func(field Fld, from, to any) {
		events = append(events, ev("ev.chg", field, from, to, reason))
	}

	if p.Title != nil {
		v := strings.TrimSpace(*p.Title)
		if err := checkTitle(v); err != nil {
			return err
		}
		if v != cur.Title {
			change("Summary", cur.Title, v)
			next.Title = v
		}
	}
	typeChanged := false
	if p.Type != nil {
		v, err := NormType(*p.Type)
		if err != nil {
			return err
		}
		if v != "" && v != cur.Type {
			change("Type", Typ(cur.Type), Typ(v))
			next.Type = v
			typeChanged = true
		}
	}
	if p.Description != nil && *p.Description != cur.Description {
		if err := checkText(i18n.Key("err.w.description"), *p.Description); err != nil {
			return err
		}
		descEvent = len(events)
		events = append(events, textChange("Description", cur.Description, reason))
		next.Description = *p.Description
	}
	if p.Priority != nil {
		v, err := ParsePriority(*p.Priority)
		if err != nil {
			return err
		}
		if v != cur.Priority {
			change("Priority", PriorityLabel(cur.Priority), PriorityLabel(v))
			next.Priority = v
		}
	}
	if p.Assignee != nil && NormAssignee(*p.Assignee) != cur.Assignee {
		v := NormAssignee(*p.Assignee)
		change("Assignee", OptStr(cur.Assignee), OptStr(v))
		next.Assignee = v
	}
	if p.Refs != nil && *p.Refs != cur.Refs {
		if err := checkText(i18n.Key("err.w.refs"), *p.Refs); err != nil {
			return err
		}
		events = append(events, textChange("References", cur.Refs, reason))
		next.Refs = *p.Refs
	}
	if p.Due != nil && strings.TrimSpace(*p.Due) != cur.Due {
		v := strings.TrimSpace(*p.Due)
		if err := checkDue(v); err != nil {
			return err
		}
		change("Due date", OptStr(cur.Due), OptStr(v))
		next.Due = v
	}
	if p.Start != nil && strings.TrimSpace(*p.Start) != cur.Start {
		v := strings.TrimSpace(*p.Start)
		if err := checkDate(i18n.Key("err.w.start"), v); err != nil {
			return err
		}
		change("Start date", OptStr(cur.Start), OptStr(v))
		next.Start = v
	}
	if (p.Start != nil || p.Due != nil) && checkSpan(next.Start, next.Due) != nil {
		return checkSpan(next.Start, next.Due)
	}
	if p.Points != nil {
		var v *int
		if *p.Points != 0 {
			if err := checkPoints(*p.Points); err != nil {
				return err
			}
			v = p.Points
		}
		if optInt(v) != optInt(cur.Points) {
			change("Estimation", optInt(cur.Points), optInt(v))
			next.Points = v
		}
	}
	if p.Hours != nil {
		var v *float64
		if math.IsNaN(*p.Hours) {
			return i18n.Invalid("err.task.hours_nan")
		}
		if *p.Hours > 0 {
			if err := checkHours(i18n.Key("err.w.estimate"), *p.Hours); err != nil {
				return err
			}
			v = p.Hours
		}
		f := func(h *float64) string {
			if h == nil {
				return "—"
			}
			return strconv.FormatFloat(*h, 'f', -1, 64)
		}
		if f(v) != f(cur.Hours) {
			change("Original estimate", f(cur.Hours), f(v))
			next.Hours = v
		}
	}
	if p.Remaining != nil {
		var v *int
		if *p.Remaining != -1 { // -1 — снять явный остаток
			if err := checkHours(i18n.Key("err.w.remaining"), *p.Remaining); err != nil {
				return err
			}
			m := HoursToMin(*p.Remaining)
			v = &m
		}
		f := func(m *int) string {
			if m == nil {
				return "—"
			}
			return strconv.FormatFloat(minToHours(*m), 'f', -1, 64)
		}
		if optInt(v) != optInt(cur.ExplicitMin) {
			change("Remaining", f(cur.ExplicitMin), f(v))
			next.ExplicitMin = v
		}
	}
	if p.Value != nil {
		var v *int
		if *p.Value != 0 {
			if *p.Value < 1 || *p.Value > 5 {
				return i18n.Invalid("err.task.value", *p.Value)
			}
			v = p.Value
		}
		if optInt(v) != optInt(cur.Value) {
			change("Value", optInt(cur.Value), optInt(v))
			next.Value = v
		}
	}
	var newTags []string
	tagsChanged := false
	if p.Tags != nil {
		newTags = NormTags(*p.Tags)
		old, err := tagsTx(tx, id)
		if err != nil {
			return err
		}
		if strings.Join(old, ",") != strings.Join(newTags, ",") {
			if err := s.ensureLabels(tx, newTags, p.CreateLabels, author); err != nil {
				return err
			}
			tagsChanged = true
			change("Labels", OptStr(strings.Join(old, ", ")), OptStr(strings.Join(newTags, ", ")))
		}
	}

	// Проект и статус — вместе: перенос в проект с другим процессом — это и
	// смена статуса, если такого статуса там нет.
	curWF, err := LoadWorkflow(tx, cur.WorkflowID)
	if err != nil {
		return err
	}
	nextWF := curWF

	if p.Project != nil && strings.TrimSpace(*p.Project) != cur.Project {
		v := strings.TrimSpace(*p.Project)
		if err := projectWritable(tx, v); err != nil {
			return err
		}
		if nextWF, err = workflowOf(tx, v); err != nil {
			return err
		}
		change("Project", OptStr(cur.Project), OptStr(v))
		next.Project = v
		// Новый проект — новый ключ; прежний остаётся искомым (task_keys).
		if err := rememberKey(tx, cur.Key, id); err != nil {
			return err
		}
		if next.Seq, err = nextSeq(tx, v); err != nil {
			return err
		}
		var prefix string
		if v != "" {
			if err := tx.QueryRow(`SELECT COALESCE(prefix, '') FROM projects WHERE key = ?`, v).Scan(&prefix); err != nil {
				return err
			}
		}
		next.Key = taskKey(prefix, next.Seq)
		if next.Key != cur.Key {
			change("Key", OptStr(cur.Key), OptStr(next.Key))
		}

	}
	// Версия — из проекта задачи. Перенос в другой проект снимает прежнюю,
	// если вместе с ним не указана версия нового.
	if p.FixVersion != nil || next.Project != cur.Project {
		var want *int64
		if p.FixVersion != nil {
			if want, err = resolveVersion(tx, next.Project, *p.FixVersion); err != nil {
				return err
			}
		}
		if optID(want) != optID(cur.FixVersionID) {
			if err := openVersion(tx, want); err != nil {
				return err
			}
			name := "—"
			if want != nil {
				tx.QueryRow(`SELECT name FROM versions WHERE id = ?`, *want).Scan(&name)
			}
			change("Fix version", OptStr(cur.FixVersion), name)
			next.FixVersionID = want
		}
	}
	// Спринт общий для всех проектов: не закрытый; перенос задачи в
	// другой проект спринта не меняет.
	sprintEvent := -1     // событие о смене спринта: статус по правилу «спринт ⇔ статус» пишется в него же
	var sprintBare i18n.M // оно же без пояснения: у составной записи пояснение стоит в конце
	if p.Sprint != nil {
		var want *int64
		if want, err = resolveSprint(tx, *p.Sprint); err != nil {
			return err
		}
		if optID(want) != optID(cur.SprintID) {
			var name, from any = i18n.Key("ev.v.backlog"), i18n.Key("ev.v.backlog")
			if want != nil {
				var n string
				tx.QueryRow(`SELECT name FROM sprints WHERE id = ?`, *want).Scan(&n)
				name = n
			}
			if cur.SprintName != "" {
				from = cur.SprintName
			}
			change("Sprint", from, name)
			sprintEvent = len(events) - 1
			sprintBare = ev("ev.chg", Fld("Sprint"), from, name, Paren(nil))
			next.SprintID = want
		}
	}

	curSt := curWF.Status(cur.Status)
	if curSt == nil { // статус не из своего процесса — так быть не должно, но не падаем
		curSt = &workflow.WStatus{Key: cur.Status, Label: cur.Status, Category: cur.Category}
	}
	target := cur.Status
	if p.Status != nil && *p.Status != "" {
		target = *p.Status
	}
	var why Paren
	bySprint := false
	// Спринт сменился явно, статус не задан (или задан тот же, что сейчас) —
	// правило «спринт ⇔ статус». Перенос в другой проект спринт не меняет и правило не запускает;
	// тот же статус не отключает замки.
	statusGiven := p.Status != nil && *p.Status != "" && *p.Status != cur.Status
	if !statusGiven && p.Sprint != nil && nextWF.ID == curWF.ID && optID(next.SprintID) != optID(cur.SprintID) {
		to, err := SprintMoveStatus(nextWF, cur, next.SprintID)
		if err != nil && p.LeaveStarted && next.SprintID == nil && !workflow.IsClosed(cur.Category) {
			to, err = "", nil
		}
		if err != nil {
			return err
		}
		if to != "" {
			target, bySprint = to, true
		}
	}
	// Явный статус вместе со входом в спринт: шаг sprint применяется первым
	// (Backlog → To Do), переход state проверяется от него, если оттуда он есть.
	from, stepTo := cur.Status, ""
	if statusGiven && p.Sprint != nil && next.SprintID != nil && optID(next.SprintID) != optID(cur.SprintID) && nextWF.ID == curWF.ID {
		if to, err := SprintMoveStatus(nextWF, cur, next.SprintID); err == nil && to != "" && to != cur.Status && nextWF.Status(to) != nil && nextWF.CanMove(to, target) {
			from, stepTo = to, to
		}
	}
	if nextWF.ID == curWF.ID {
		// Тот же процесс: обычный переход.
		if nextWF.Status(target) == nil {
			return nextWF.UnknownStatusErr(target)
		}
		// S3: явный статус не обходит замки спринта. Незавершённую задачу нельзя
		// «закрыть и выйти» из идущего спринта, а Backlog-задача не живёт в спринте.
		if statusGiven && p.Sprint != nil && optID(next.SprintID) != optID(cur.SprintID) {
			tc := nextWF.Status(target).Category
			if cur.SprintState == "active" && next.SprintID == nil && workflow.IsClosed(tc) {
				return i18n.Invalid("err.task.in_active_sprint", cur.Handle(), cur.SprintName)
			}
			if next.SprintID != nil && tc == "backlog" && !workflow.IsClosed(cur.Category) {
				lb := nextWF.Status(target).Label
				return i18n.Invalid("err.task.sprint_status", cur.Handle(), lb, lb)
			}
		}
		if !nextWF.CanMove(from, target) {
			return nextWF.TransitionErr(from, target)
		}
	} else {
		// Другой процесс. Карточка встаёт туда, куда её отвёл бы переезд
		// (тот же ключ, иначе та же категория); явный статус — только этот же
		// или один разрешённый шаг от него в новом процессе. И если шаг меняет
		// категорию, такой шаг должен разрешать и старый процесс — иначе
		// «уйти в свободный процесс и вернуться» обходило бы строгий.
		mapped := nextWF.MapTo(*curSt)
		if p.Status == nil || *p.Status == "" {
			target = mapped
		}
		ts := nextWF.Status(target)
		if ts == nil {
			return nextWF.UnknownStatusErr(target)
		}
		// Как и в одном процессе: Backlog-задача не живёт в спринте — карточка не
		// должна оказаться в Backlog внутри спринта после переезда.
		if next.SprintID != nil && ts.Category == "backlog" && !workflow.IsClosed(cur.Category) {
			return i18n.Invalid("err.task.sprint_status_new", cur.Handle(), ts.Label, ts.Label)
		}
		if target != mapped && !nextWF.CanMove(mapped, target) {
			return i18n.Invalid("err.task.move_project_wf",
				nextWF.Name, nextWF.Status(mapped).Label, ts.Label, workflow.StatusNames(append([]workflow.WStatus{*nextWF.Status(mapped)}, nextWF.AllowedFrom(mapped)...)))
		}
		if ts.Category != curSt.Category && !curWF.Free() && !curWF.ReachesCategory(cur.Status, ts.Category) {
			return i18n.Invalid("err.task.move_out_wf",
				curWF.Name, curSt.Label, workflow.CategoryLabel(ts.Category), workflow.StatusNames(curWF.AllowedFrom(cur.Status)))
		}
		why = Paren{ev("ev.why_move_wf", nextWF.Name)}
	}
	nextSt := nextWF.Status(target)
	// Смена статуса — и смена ключа, и смена категории при том же ключе
	// (перенос в процесс, где у того же ключа другой смысл).
	statusChanged := target != cur.Status || nextSt.Category != cur.Category
	if statusChanged {
		next.Status = target
		next.Category = nextSt.Category
		notes := append(append(Paren{}, why...), reason...)
		status := func(from, to St, n Paren) i18n.M { return ev("ev.chg", Fld("State"), from, to, n) }
		// Шаг sprint и шаг state — отдельные изменения «State» одной записи.
		var parts []i18n.M
		prev := stOf(curWF, curSt)
		if stepTo != "" {
			step := stOf(nextWF, nextWF.Status(stepTo))
			if target == stepTo {
				parts = append(parts, status(prev, step, notes))
			} else {
				parts = append(parts, status(prev, step, nil))
			}
			prev = step
		}
		if stepTo == "" || target != stepTo {
			parts = append(parts, status(prev, stOf(nextWF, nextSt), notes))
		}
		if (bySprint || stepTo != "") && sprintEvent >= 0 {
			// Одна запись и одно уведомление: «Sprint: — → Sprint 4, State: Backlog → To Do».
			events[sprintEvent] = evJoin(append([]i18n.M{sprintBare}, parts...)...)
		} else {
			events = append(events, parts...)
		}
		switch {
		case workflow.IsClosed(nextSt.Category) && !workflow.IsClosed(cur.Category):
			next.DoneAt = s.Stamp()
		case !workflow.IsClosed(nextSt.Category):
			next.DoneAt = ""
		}
	}
	// Закрытый спринт — история: пока задача в нём сделана (или отменена), её из
	// него не переносят и SP не меняют. Переоткрытая вынимается из него и планируется заново;
	// отчёт закрытого читает замороженный sprint_tasks.
	if cur.SprintState == "closed" && workflow.IsClosed(cur.Category) {
		reopened := !workflow.IsClosed(next.Category)
		switch {
		case reopened:
			if optID(next.SprintID) == optID(cur.SprintID) {
				next.SprintID = nil
				events = append(events, ev("ev.sprint_detached", cur.SprintName))
			}
		case next.Project != cur.Project:
			return i18n.Invalid("err.task.closed_sprint_move", cur.Handle(), cur.SprintName)
		case optID(next.SprintID) != optID(cur.SprintID):
			return i18n.Invalid("err.task.completed_sprint_move", cur.Handle(), cur.SprintName)
		case optInt(next.Points) != optInt(cur.Points):
			return i18n.Invalid("err.task.closed_sprint_estimate", cur.Handle(), cur.SprintName)
		}
	}

	// Родитель — связь subtask_of: снять прежнюю, поставить новую теми же
	// проверками, что и POST /links (цикл, эпик без родителя, архив).
	var curParent, newParent int64
	if p.Parent != nil {
		if *p.Parent != "" {
			if newParent, err = ResolveRef(tx, *p.Parent); err != nil {
				return err
			}
		}
		err := tx.QueryRow(`SELECT src FROM task_links WHERE kind = 'parent' AND dst = ?`, id).Scan(&curParent)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	parentChanged := newParent != curParent

	if len(p.Fields) > 0 {
		custom, evs, err := applyChecks(tx, next.Project, cur.Custom, p.Fields, author, s.Stamp())
		if err != nil {
			return err
		}
		if len(evs) > 0 {
			next.Custom = custom
			events = append(events, evs...)
		}
	}
	// Единственное место проверки DoR/DoD. После отметок запроса: «отметить и закрыть» — один вызов.
	if next.Category != cur.Category {
		evs, err := checkTransition(tx, p.AckWarnings, p.warned, next.Project, next.Custom, cur.Category, next.Category, cur.Handle())
		if err != nil {
			return err
		}
		events = append(events, evs...)
	}

	comment := strings.TrimSpace(p.Comment)
	if err := checkText(i18n.Key("err.w.comment"), comment); err != nil {
		return err
	}
	if len(events) == 0 && comment == "" && !parentChanged {
		return nil // ничего не поменялось — и в журнал писать нечего
	}
	if (len(events) > 0 || parentChanged) && cur.ProjectArchived {
		return i18n.Invalid("err.task.archived_project", cur.Project, id)
	}
	if len(events) > 0 {
		var due, doneAt any
		if next.Due != "" {
			due = next.Due
		}
		var start any
		if next.Start != "" {
			start = next.Start
		}
		if next.DoneAt != "" {
			doneAt = next.DoneAt
		}
		if _, err := tx.Exec(`UPDATE tasks SET title=?, description=?, status=?, project=?, priority=?, assignee=?, refs=?,
			due=?, points=?, hours=?, value=?, search=?, updated_at=?, done_at=?, type=?, seq=?, fix_version=?, sprint=?, remaining_min=?, start_date=?, custom=? WHERE id=?`,
			next.Title, next.Description, next.Status, s.Dialect.noProject(next.Project), next.Priority, next.Assignee, next.Refs,
			due, next.Points, next.Hours, next.Value, searchText(next.Title, next.Description, next.Refs, next.Project),
			s.Stamp(), doneAt, next.Type, next.Seq, next.FixVersionID, next.SprintID, next.ExplicitMin, start, next.Custom, id); err != nil {
			return err
		}
		if typeChanged {
			if err := typeConflict(tx, id); err != nil {
				return err
			}
		}
		if tagsChanged {
			if _, err := tx.Exec(`DELETE FROM task_tags WHERE task_id = ?`, id); err != nil {
				return err
			}
			for _, t := range newTags {
				if _, err := tx.Exec(`INSERT INTO task_tags(task_id, tag) VALUES (?,?)`, id, t); err != nil {
					return err
				}
			}
		}
		for i, e := range events {
			eid, err := s.logIDTx(tx, id, author, e)
			if err != nil {
				return err
			}
			if i == descEvent {
				if err := s.mentionTx(tx, id, eid, author, next.Description, cur.Description); err != nil {
					return err
				}
			}
		}
	} else {
		if _, err := tx.Exec(`UPDATE tasks SET updated_at = ? WHERE id = ?`, s.Stamp(), id); err != nil {
			return err
		}
	}
	if parentChanged {
		if curParent != 0 {
			// Снятие связи пишет событие и прежнему родителю: его проект в
			// архиве — отказ, как у DELETE …/links (Unlink).
			if err := linkable(tx, curParent); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM task_links WHERE kind = 'parent' AND src = ? AND dst = ?`, curParent, id); err != nil {
				return err
			}
			onSrc, onDst := linkPhrases(tx, "parent", curParent, id)
			if err := s.touchLog(tx, curParent, author, ev("ev.link_removed", onSrc)); err != nil {
				return err
			}
			if err := s.touchLog(tx, id, author, ev("ev.link_removed", onDst)); err != nil {
				return err
			}
		}
		if newParent != 0 {
			if err := s.linkTx(tx, id, "subtask_of", newParent, author); err != nil {
				return err
			}
		}
	}
	if comment != "" {
		if _, err := s.commentTx(tx, id, author, comment); err != nil {
			return err
		}
	}
	if statusChanged && workflow.IsClosed(nextSt.Category) != workflow.IsClosed(cur.Category) {
		if err := s.blockerChanged(tx, id, workflow.IsClosed(nextSt.Category), author); err != nil {
			return err
		}
	}
	return nil
}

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

// BulkFailure — почему не прошла одна задача пакета.
type BulkFailure struct {
	ID    int64  `json:"id"`
	Error string `json:"error"`
	Code  string `json:"code,omitempty"`
	// Err — исходная ошибка: ответ собирает по ней текст на языке запроса.
	Err error `json:"-"`
	// Conflict — задачу изменили после if_updated_at: клиент перечитывает и
	// повторяет, а не правит запрос (ответ — 409, а не 400).
	Conflict bool `json:"conflict,omitempty"`
	// Warnings — режим warn без ack_warnings: задача пошла бы с неотмеченными пунктами (ответ — 409).
	Warnings []string    `json:"warnings,omitempty"`
	Unmet    []UnmetList `json:"unmet,omitempty"`
}

// BulkError — пакет не применён целиком; Failures — все задачи, которые не прошли.
type BulkError struct{ Failures []BulkFailure }

func (e *BulkError) Error() string { return e.Text(i18n.LangEN) }

// Text — сводка отказов на языке запроса.
func (e *BulkError) Text(lang string) string {
	fs := e.LocalFailures(lang)
	parts := make([]string, len(fs))
	for i, f := range fs {
		parts[i] = fmt.Sprintf("#%d: %s", f.ID, f.Error)
	}
	return i18n.Tr(lang, "err.bulk.failed", strings.Join(parts, "; "))
}

func (e *BulkError) Code() string { return "err.bulk.failed" }

// failureOf — отказ одной задачи пакета: текст по-английски для логов, ошибка и код — для ответа.
func failureOf(id int64, err error) BulkFailure {
	return BulkFailure{ID: id, Error: err.Error(), Code: i18n.ErrKey(err), Err: err}
}

// LocalFailures — копия отказов с текстами на языке запроса.
func (e *BulkError) LocalFailures(lang string) []BulkFailure {
	out := make([]BulkFailure, len(e.Failures))
	copy(out, e.Failures)
	for i := range out {
		if out[i].Err != nil {
			out[i].Error = i18n.ErrText(lang, out[i].Err)
		}
	}
	return out
}

func (e *BulkError) Unwrap() error { return i18n.ErrInvalid }

// Is — пакет с отказом-конфликтом отвечает 409: errCode проверяет ErrConflict раньше ErrInvalid.
// Мягкие отказы (warn) дают 409 только когда жёстких нет: иначе повтор с ack_warnings ответил бы 400.
func (e *BulkError) Is(target error) bool {
	if target != i18n.ErrConflict {
		return false
	}
	soft, hard := false, false
	for _, f := range e.Failures {
		switch {
		case f.Conflict:
			return true
		case len(f.Warnings) > 0:
			soft = true
		default:
			hard = true
		}
	}
	return soft && !hard
}

// Bulk применяет одну правку к нескольким задачам одной транзакцией: всё или ничего. category
// вместо p.Status — у каждой задачи свой процесс: берётся первый статус категории, куда можно.
func (s *Store) Bulk(ctx context.Context, ids []int64, p Patch, category string) ([]*Task, error) {
	if err := s.checkPatchTargets(ctx, p); err != nil {
		return nil, err
	}
	res, err := s.bulk(ctx, ids, category, p.AckWarnings, nil, func(*Task) Patch { return p }, false)
	if err != nil {
		return nil, err
	}
	return res.Tasks, nil
}

// BulkInput — массовая правка полей. Пустое поле не трогается; sprint и
// fix_version "" не годятся (это «не менять») — снять: "backlog" / "none".
type BulkInput struct {
	IDs          []int64  `json:"-"`
	Status       string   `json:"status"`
	Category     string   `json:"category"`
	Assignee     *string  `json:"assignee"` // "" — снять исполнителя
	Priority     string   `json:"priority"`
	Sprint       string   `json:"sprint"`      // номер, имя, active; backlog — убрать из спринта
	FixVersion   string   `json:"fix_version"` // номер, имя; none — снять
	AddLabels    []string `json:"add_labels"`
	RemoveLabels []string `json:"remove_labels"`
	CreateLabels bool     `json:"create_labels"`
	Type         string   `json:"type"`     // task, bug, story, epic, subtask — правила смены типа те же, что у PATCH
	Estimate     *int     `json:"estimate"` // SP из шкалы; 0 — снять оценку
	Parent       FlexRef  `json:"parent"`   // номер или ключ родителя; none, 0 или "-" — снять
	Comment      string   `json:"comment"`
	Author       string   `json:"author"`
	// DryRun — те же проверки в транзакции, которая откатывается: без записи,
	// истории, аудита и уведомлений. Ответ — задачи «после» и итоги спринтов.
	DryRun      bool `json:"dry_run"`
	AckWarnings bool `json:"ack_warnings"`
}

// FlexRef — ссылка на задачу, которую присылают числом или строкой: 12, "12", "TSK-12".
type FlexRef string

func (r *FlexRef) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*r = FlexRef(s)
		return nil
	}
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return i18n.Invalid("err.task.parent")
	}
	*r = FlexRef(n.String())
	return nil
}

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

type TaskWarnings struct {
	ID       int64    `json:"id"`
	Warnings []string `json:"warnings"`
}

type SprintDelta struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	State       string  `json:"state"`
	Before      int     `json:"points_before"`
	After       int     `json:"points_after"`
	TasksBefore int     `json:"tasks_before"`
	TasksAfter  int     `json:"tasks_after"`
	Capacity    *int    `json:"capacity,omitempty"`
	Velocity    float64 `json:"velocity,omitempty"` // среднее «сделано» трёх последних закрытых спринтов проекта
}

// errDryRun — откат пробного прогона пакета: Write() откатывает всё, что fn сделала.
var errDryRun = errors.New("dry run")

const BulkMax = 500

// BulkEdit — массовая правка: статус (по переходам каждой задачи) или категория,
// исполнитель, приоритет, спринт, версия, метки. Всё или ничего.
func (s *Store) BulkEdit(ctx context.Context, in BulkInput) (*BulkResult, error) {
	if in.Status != "" && in.Category != "" {
		return nil, i18n.Invalid("err.bulk.status_or_category")
	}
	add, remove := NormTags(in.AddLabels), NormTags(in.RemoveLabels)
	for _, a := range add {
		for _, r := range remove {
			if a == r {
				return nil, i18n.Invalid("err.bulk.label_both", a)
			}
		}
	}
	p := Patch{Author: in.Author, Comment: strings.TrimSpace(in.Comment), CreateLabels: in.CreateLabels}
	if in.Status != "" {
		p.Status = &in.Status
	}
	if in.Assignee != nil {
		p.Assignee = in.Assignee
	}
	if v := strings.TrimSpace(in.Priority); v != "" {
		p.Priority = &v
	}
	if v := strings.TrimSpace(in.Sprint); v != "" {
		if strings.EqualFold(v, "backlog") || strings.EqualFold(v, "none") || v == "-" {
			v = ""
		}
		p.Sprint = &v
	}
	if v := strings.TrimSpace(in.FixVersion); v != "" {
		if v == "-" {
			v = "none"
		}
		p.FixVersion = &v
	}
	if v := strings.TrimSpace(in.Type); v != "" {
		p.Type = &v
	}
	if in.Estimate != nil {
		n := *in.Estimate
		p.Points = &n // 0 — снять; шкалу проверяет updateTx
	}
	if v := strings.TrimSpace(string(in.Parent)); v != "" {
		v = strings.TrimSpace(strings.TrimPrefix(v, "#"))
		if v == "0" || v == "-" || strings.EqualFold(v, "none") {
			v = ""
		}
		p.Parent = &v
	}
	if err := s.checkPatchTargets(ctx, p); err != nil {
		return nil, err
	}
	if p.Status == nil && in.Category == "" && p.Assignee == nil && p.Priority == nil && p.Sprint == nil &&
		p.FixVersion == nil && p.Type == nil && p.Points == nil && p.Parent == nil && len(add) == 0 && len(remove) == 0 {
		return nil, BulkNothing()
	}
	var labels func(tx *sql.Tx) error
	if len(add) > 0 {
		labels = func(tx *sql.Tx) error { return s.ensureLabels(tx, add, in.CreateLabels, in.Author) }
	}
	return s.bulk(ctx, in.IDs, in.Category, in.AckWarnings, labels, func(cur *Task) Patch {
		one := p
		if len(add) > 0 || len(remove) > 0 {
			drop := map[string]bool{}
			for _, r := range remove {
				drop[r] = true
			}
			var tags []string
			for _, t := range cur.Tags {
				if !drop[t] {
					tags = append(tags, t)
				}
			}
			tags = NormTags(append(tags, add...))
			if tags == nil {
				tags = []string{}
			}
			one.Tags = &tags
		}
		return one
	}, in.DryRun)
}

// bulk — общий проход пакета: before — проверка до задач (метки), patch —
// правка для каждой по её текущему состоянию.
func (s *Store) bulk(ctx context.Context, ids []int64, category string, ack bool, before func(*sql.Tx) error, patch func(*Task) Patch, dry bool) (*BulkResult, error) {
	if len(ids) == 0 {
		return nil, i18n.Invalid("err.bulk.empty_list")
	}
	if err := s.writeIDs(ctx, ids...); err != nil {
		return nil, err
	}
	if len(ids) > BulkMax {
		return nil, i18n.Invalid("err.bulk.too_many", len(ids), BulkMax)
	}
	if category != "" && !workflow.ValidCategory(category) {
		return nil, i18n.Invalid("err.jql.category", category)
	}
	res := &BulkResult{DryRun: dry}
	err := s.Write(ctx, func(tx *sql.Tx) error {
		if before != nil {
			if err := before(tx); err != nil {
				return err
			}
		}
		pointsBefore, err := sprintPoints(tx)
		if err != nil {
			return err
		}
		var fails []BulkFailure
		seen := map[int64]bool{}
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			// Точка сохранения на задачу: отказ одной не должен оставить
			// половину её изменений, а проверка остальных — продолжаться.
			if _, err := tx.Exec(`SAVEPOINT bulk_one`); err != nil {
				return err
			}
			cur, err := getTx(tx, id)
			if errors.Is(err, i18n.ErrNotFound) {
				fails = append(fails, failureOf(id, err))
				if _, err := tx.Exec(`RELEASE bulk_one`); err != nil {
					return err
				}
				continue
			}
			if err != nil {
				return err
			}
			one := patch(cur)
			if category != "" {
				st, err := statusForCategory(tx, id, category)
				if err != nil {
					return err
				}
				one.Status = st
			}
			var warned []string
			one.warned = &warned
			one.AckWarnings = one.AckWarnings || ack
			if err := s.updateTx(tx, id, one); err != nil {
				if !errors.Is(err, i18n.ErrInvalid) && !errors.Is(err, i18n.ErrNotFound) && !errors.Is(err, i18n.ErrConflict) {
					return err
				}
				w := warnsOf(err)
				f := failureOf(id, err)
				f.Conflict, f.Warnings, f.Unmet = errors.Is(err, i18n.ErrConflict) && w == nil, w, unmetOfErr(err)
				fails = append(fails, f)
				if _, err := tx.Exec(`ROLLBACK TO bulk_one`); err != nil {
					return err
				}
			} else if len(warned) > 0 {
				res.Warnings = append(res.Warnings, TaskWarnings{ID: id, Warnings: warned})
			}
			if _, err := tx.Exec(`RELEASE bulk_one`); err != nil {
				return err
			}
		}
		if len(fails) > 0 {
			return &BulkError{Failures: fails}
		}
		if res.Sprints, err = s.sprintDeltas(tx, pointsBefore); err != nil {
			return err
		}
		if dry {
			// Задачи «после» — из этой же транзакции: она откатится.
			seen := map[int64]bool{}
			for _, id := range ids {
				if seen[id] {
					continue
				}
				seen[id] = true
				t, err := getTx(tx, id)
				if err != nil {
					return err
				}
				res.Tasks = append(res.Tasks, t)
			}
			if err := s.decorateIn(ctx, tx, res.Tasks); err != nil {
				return err
			}
			return errDryRun
		}
		return nil
	})
	if dry && errors.Is(err, errDryRun) {
		res.Count = len(res.Tasks)
		return res, nil
	}
	if err != nil {
		return nil, err
	}
	// Перечитать одним запросом, в порядке ids.
	got, err := s.List(ctx, Filter{IDs: ids})
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]*Task, len(got))
	for _, t := range got {
		byID[t.ID] = t
	}
	res.Tasks = make([]*Task, 0, len(ids))
	for _, id := range ids {
		if t := byID[id]; t != nil {
			res.Tasks = append(res.Tasks, t)
		}
	}
	res.Count = len(res.Tasks)
	return res, nil
}

// sprintLoad — объём незакрытого спринта: SP и число задач.
type sprintLoad struct{ pts, n int }

// sprintPoints — незакрытые спринты: номер → SP и число задач.
func sprintPoints(tx *sql.Tx) (map[int64]sprintLoad, error) {
	rows, err := tx.Query(`SELECT t.sprint, COALESCE(SUM(t.points), 0), COUNT(*) FROM tasks t JOIN sprints sp ON sp.id = t.sprint
		WHERE sp.state <> 'closed' GROUP BY t.sprint`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]sprintLoad{}
	for rows.Next() {
		var id int64
		var l sprintLoad
		if err := rows.Scan(&id, &l.pts, &l.n); err != nil {
			return nil, err
		}
		out[id] = l
	}
	return out, rows.Err()
}

// sprintDeltas — спринты, чей состав изменился после правки, с ёмкостью и velocity.
func (s *Store) sprintDeltas(tx *sql.Tx, before map[int64]sprintLoad) ([]SprintDelta, error) {
	after, err := sprintPoints(tx)
	if err != nil {
		return nil, err
	}
	ids := map[int64]bool{}
	for id, v := range after {
		if before[id] != v {
			ids[id] = true
		}
	}
	for id, v := range before {
		if after[id] != v {
			ids[id] = true
		}
	}
	var out []SprintDelta
	for id := range ids {
		sp, err := sprintTx(s, tx, id)
		if err != nil {
			return nil, err
		}
		d := SprintDelta{ID: id, Name: sp.Name, State: sp.State, Before: before[id].pts, After: after[id].pts,
			TasksBefore: before[id].n, TasksAfter: after[id].n, Capacity: sp.Capacity}
		if d.Velocity, err = s.VelocityAvg(tx, 3); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// statusForCategory — первый статус категории, куда задачу id можно перевести
// из текущего (или текущий, если он уже этой категории). nil — задачи нет:
// пусть updateTx скажет «не найдена».
func statusForCategory(tx *sql.Tx, id int64, cat string) (*string, error) {
	t, err := getTx(tx, id)
	if errors.Is(err, i18n.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if t.Category == cat {
		return &t.Status, nil
	}
	w, err := LoadWorkflow(tx, t.WorkflowID)
	if err != nil {
		return nil, err
	}
	for _, st := range w.AllowedFrom(t.Status) {
		if st.Category == cat {
			k := st.Key
			return &k, nil
		}
	}
	if first := w.FirstOf(cat); first != nil {
		k := first.Key
		return &k, nil // updateTx откажет с перечнем разрешённого
	}
	k := "—"
	return &k, nil
}

// blockerChanged пишет событие задачам, которые блокирует id, когда тот закрылся или открылся
// снова. Статус блокируемой не трогаем: «Blocked by» выводится из связей, а исполнителя будит
// событие «Unblocked: …» при закрытии последнего блокера.
func (s *Store) blockerChanged(tx *sql.Tx, id int64, nowClosed bool, author string) error {
	// Задачи архивных проектов только для чтения — и событий им не пишем.
	rows, err := tx.Query(`SELECT l.dst, ds.category FROM task_links l JOIN task_state ds ON ds.task_id = l.dst
		WHERE l.kind = '`+linkBlocks+`' AND l.src = ? AND NOT ds.project_archived`, id)
	if err != nil {
		return err
	}
	var blocked []int64
	for rows.Next() {
		var d int64
		var st string
		if err := rows.Scan(&d, &st); err != nil {
			rows.Close()
			return err
		}
		if !workflow.IsClosed(st) {
			blocked = append(blocked, d)
		}
	}
	rows.Close()
	for _, d := range blocked {
		open, err := openBlockersTx(tx, d)
		if err != nil {
			return err
		}
		var msg i18n.M
		unblocked := false
		switch {
		case nowClosed && len(open) == 0:
			var wf int64
			var key, label string
			if err := tx.QueryRow(`SELECT st.workflow_id, t.status, st.label FROM task_state st JOIN tasks t ON t.id = st.task_id WHERE st.task_id = ?`, id).Scan(&wf, &key, &label); err != nil {
				return err
			}
			msg = ev("ev.unblocked", blockerName(tx, id), St{WF: wf, Key: key, Lab: label})
			unblocked = true
		case nowClosed:
			msg = ev("ev.blocker_closed", taskLabel(tx, id), labelList(tx, open))
		default:
			msg = ev("ev.blocker_reopened", taskLabel(tx, id))
		}
		if err := s.touchLog(tx, d, author, msg); err != nil {
			return err
		}
		if unblocked {
			if err := s.notifyAssignee(tx, d, author); err != nil {
				return err
			}
		}
	}
	return nil
}

// blockerName — «KEY Название» (без ключа — «#номер Название») для событий.
func blockerName(q Querier, id int64) string {
	key, title, ok := TaskInfo(q, id)
	if !ok {
		return "#" + strconv.FormatInt(id, 10)
	}
	if key == "" {
		key = "#" + strconv.FormatInt(id, 10)
	}
	return key + " " + ShortTitle(title)
}

// notifyAssignee — уведомление исполнителю о последней записи журнала задачи, если
// триггер наблюдателей его не позвал (исполнитель мог не следить за задачей).
func (s *Store) notifyAssignee(tx *sql.Tx, taskID int64, author string) error {
	var assignee string
	var eid int64
	if err := tx.QueryRow(`SELECT t.assignee, (SELECT MAX(id) FROM entries WHERE task_id = t.id) FROM tasks t WHERE t.id = ?`, taskID).Scan(&assignee, &eid); err != nil {
		return err
	}
	if assignee == "" || assignee == author || serviceNames[assignee] || eid == 0 {
		return nil
	}
	_, err := tx.Exec(`INSERT INTO notifications(who, task_id, entry_id, kind, at) VALUES (?,?,?, 'watch', ?) ON CONFLICT DO NOTHING`,
		assignee, taskID, eid, s.Stamp())
	return err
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
	if err := checkText(i18n.Key("err.w.comment"), text); err != nil {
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
		e.ID, err = s.commentTx(tx, id, e.Author, e.Text)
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
