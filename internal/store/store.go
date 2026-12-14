package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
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
	TimeLayout = issue.TimeLayout
	DateLayout = issue.DateLayout

	maxTitle = issue.MaxTitle
	MaxText  = issue.MaxText
)

// Разбор JQL, правка полей REST и текст отказа пакетной правки подставляет пакет jql (init): реестр полей живёт выше хранилища.
var (
	CompileJQL = func(context.Context, Querier, Dialect, string, time.Time) (*JQLQuery, error) {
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

// Модели задачи живут в internal/issue; здесь — их прежние имена.
type (
	Task       = issue.Task
	Rollup     = issue.Rollup
	BlockerRef = issue.BlockerRef
	Relations  = issue.Relations
	Ref        = issue.Ref
)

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

// TaskDetail — карточка задачи, собранная сервисом; наружу уходит service.TaskDetailDTO.
type TaskDetail struct {
	Task
	Relations Relations
	Log       []Entry
	// Allowed — куда можно перевести задачу из текущего статуса.
	Allowed []workflow.WStatus
	// Worklog — журнал работ, свежие сверху.
	Worklog []*Worklog
	// Attachments — вложения.
	Attachments []*Attachment
	// Watchers — кто следит.
	Watchers []Watcher
}

// Filter и Summary — модели чтения задач из internal/issue.
type (
	Filter  = issue.TaskFilter
	Summary = issue.Summary
)

var Summarize = issue.Summarize

type StatusPoints = issue.StatusPoints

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

func (s *Store) Today() string { return s.Now().Format(DateLayout) }

func PriorityLabel(p int) string { return issue.PriorityLabel(p) }

func NormAssignee(a string) string { return issue.NormAssignee(a) }

func searchText(title, desc, refs, project string) string {
	return strings.ToLower(title + "\n" + desc + "\n" + refs + "\n" + project)
}

func authorOr(a string) string {
	return issue.AuthorOr(a)
}

// logTx пишет событие в журнал задачи: ключ и аргументы, а в text — запасной текст на языке по умолчанию.
func (s *Store) logTx(ctx context.Context, tx *sql.Tx, id int64, author string, e i18n.M) error {
	_, err := s.logIDTx(ctx, tx, id, author, e)
	return err
}

// touchLog сдвигает updated_at задачи и пишет событие.
func (s *Store) touchLog(ctx context.Context, tx *sql.Tx, id int64, author string, e i18n.M) error {
	if _, err := tx.ExecContext(ctx, `UPDATE tasks SET updated_at = ? WHERE id = ?`, s.Stamp(), id); err != nil {
		return err
	}
	return s.logTx(ctx, tx, id, author, e)
}

// logIDTx — то же, с номером записи.
func (s *Store) logIDTx(ctx context.Context, tx *sql.Tx, id int64, author string, e i18n.M) (int64, error) {
	return InsertID(ctx, tx, `INSERT INTO entries(task_id, kind, author, text, at, key, args) VALUES (?, 'event', ?, ?, ?, ?, ?)`,
		id, author, evPlain(e), s.Stamp(), e.Key, marshalArgs(e.Args))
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

// TextMatch — условие «col содержит v»; и col, и v приходят в нижнем регистре. LIKE … ESCAPE —
// единственный оператор, который ходит в триграммный GIN Postgres (strpos индекс не использует).
func TextMatch(col, v string) (string, []any) {
	return col + ` LIKE ? ESCAPE '\'`, []any{"%" + likeEscape(v) + "%"}
}

func likeEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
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

func OptStr(s string) string { return issue.OptStr(s) }

func textChange(field Fld, old string, reason Paren) i18n.M {
	return issue.TextChange(field, old, reason)
}

func tagsTx(ctx context.Context, tx *sql.Tx, id int64) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT tag FROM task_tags WHERE task_id = ? ORDER BY tag`, id)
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

func openBlockersTx(ctx context.Context, tx *sql.Tx, id int64) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT l.src FROM task_links l JOIN task_state bs ON bs.task_id = l.src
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

// rebalanceTx раздаёт всем задачам короткие равномерные ранги в прежнем порядке.
// Сначала всем — временные ключи заведомо выше любых настоящих (иначе UNIQUE(rank)
// споткнулся бы о ещё не переписанного соседа), потом окончательные. Ранг — служебное поле:
// в журнал не пишется, updated_at не трогает.
func rebalanceTx(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM tasks ORDER BY rank`)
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
		tmp := strings.Repeat("z", issue.RankMaxLen+8) + strconv.FormatInt(id, 36) + "1"
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET rank = ? WHERE id = ?`, tmp, id); err != nil {
			return err
		}
	}
	for i, k := range issue.SpacedRanks(len(ids)) {
		if _, err := tx.ExecContext(ctx, `UPDATE tasks SET rank = ? WHERE id = ?`, k, ids[i]); err != nil {
			return err
		}
	}
	return nil
}
