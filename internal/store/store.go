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

var PointScale = issue.PointScale

const (
	TimeLayout = issue.TimeLayout
	DateLayout = issue.DateLayout

	maxTitle = issue.MaxTitle
	MaxText  = issue.MaxText
)

// Подставляет пакет jql (init): реестр полей живёт выше хранилища.
var (
	CompileJQL = func(context.Context, Querier, Dialect, string, time.Time) (*JQLQuery, error) {
		panic(hookUnset("CompileJQL", "jql.go"))
	}
	RewriteJQLStatuses = func(context.Context, Querier, Dialect, string, time.Time, bool) (string, error) {
		panic(hookUnset("RewriteJQLStatuses", "status_rewrite.go"))
	}
	// sight по номеру статуса даёт номер видимого статуса с тем же ключом (0 — нет) и существует ли сам номер. Ошибка — запрос держится за невидимое.
	NarrowJQLStatuses = func(_ context.Context, _ Querier, _ Dialect, _ string, _ time.Time, sight func(int64) (int64, bool)) (string, JQLFacts, error) {
		panic(hookUnset("NarrowJQLStatuses", "status_rewrite.go"))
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

type (
	Task       = issue.Task
	Rollup     = issue.Rollup
	BlockerRef = issue.BlockerRef
	Relations  = issue.Relations
	Ref        = issue.Ref
)

type TaskDetail struct {
	Task
	Relations   Relations
	Log         []Entry
	Allowed     []workflow.WStatus
	Worklog     []*Worklog
	Attachments []*Attachment
	Watchers    []Watcher
	Sprints     []issue.TaskSprint
	Git         []*issue.GitWork
}

type (
	Filter  = issue.TaskFilter
	Summary = issue.Summary
)

var Summarize = issue.Summarize

type StatusPoints = issue.StatusPoints

type Store struct {
	DB      *sql.DB
	Dialect Dialect
	// Тот же объект, что и d.
	f Features
	// Проверка цикла и вставка связи должны видеть одно и то же состояние.
	mu           sync.Mutex
	Now          func() time.Time
	archiveAfter time.Duration
	// nil — без копии (тесты).
	Snapshot        func(context.Context) error
	schemaBackupDir string
	Files           *Files
}

// Пустой schemaBackupDir — без снимка.
func OpenStore(path string, archiveAfter time.Duration, schemaBackupDir ...string) (*Store, error) {
	// secure_delete: стёртое затирается нулями в файле базы, а не лежит в свободных страницах.
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=secure_delete(1)"
	if path != ":memory:" {
		dsn += "&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// :memory: иначе была бы своей базой на каждое соединение.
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

func (s *Store) Ping(ctx context.Context) error { return s.DB.PingContext(ctx) }

func (s *Store) Stamp() string { return s.Now().UTC().Format(TimeLayout) }

func (s *Store) Today() string { return s.Now().Format(DateLayout) }

func PriorityLabel(p int) string { return issue.PriorityLabel(p) }

func NormAssignee(a string) string { return issue.NormAssignee(a) }

func Owner() string { return issue.Owner() }

func searchText(title, desc, refs, project string) string {
	return strings.ToLower(title + "\n" + desc + "\n" + refs + "\n" + project)
}

func authorOr(a string) string {
	return issue.AuthorOr(a)
}

// Связь linkBlocks, чей блокер (src) ещё не в закрытой категории.
const (
	linkBlocks          = "blocks"
	closedCategoriesSQL = `'done', 'cancelled'`
	// `status = blocked` в старых запросах и фильтрах читается как «есть открытые блокеры». Статус с таким ключом, заведённый владельцем позже, имеет приоритет.
	LegacyBlockedKey = "blocked"
)

const OpenBlockerSQL = `EXISTS (SELECT 1 FROM task_links l JOIN task_state bs ON bs.task_id = l.src
	WHERE l.kind = '` + linkBlocks + `' AND l.dst = t.id AND bs.category NOT IN (` + closedCategoriesSQL + `))`

// Обязан совпадать с scoreOrderSQL: правя формулу, правьте обе.
func scoreOf(value, points int) float64 {
	sc := float64(value) / float64(points)
	return float64(int(sc*100+0.5)) / 100
}

const scoreOrderSQL = `(t.value IS NULL OR t.points IS NULL), CAST(t.value AS REAL) / t.points DESC`

// col и v приходят в нижнем регистре. LIKE … ESCAPE — единственный оператор, который ходит в триграммный GIN Postgres (strpos индекс не использует).
func TextMatch(col, v string) (string, []any) {
	return col + ` LIKE ? ESCAPE '\'`, []any{"%" + likeEscape(v) + "%"}
}

func likeEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

type Patch = issue.Patch

func optID(p *int64) string { return issue.OptID(p) }

func OptStr(s string) string { return issue.OptStr(s) }

func textChange(field Fld, old string, reason Paren) i18n.M {
	return issue.TextChange(field, old, reason)
}

type (
	BulkFailure  = issue.BulkFailure
	BulkError    = issue.BulkError
	BulkInput    = issue.BulkInput
	FlexRef      = issue.FlexRef
	TaskWarnings = issue.TaskWarnings
	SprintDelta  = issue.SprintDelta
)

const BulkMax = issue.BulkMax

type BulkResult struct {
	Tasks    []*Task        `json:"tasks"`
	Count    int            `json:"count"`
	DryRun   bool           `json:"dry_run,omitempty"`
	Sprints  []SprintDelta  `json:"sprints,omitempty"`
	Warnings []TaskWarnings `json:"warnings,omitempty"`
}

func HashList(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = "#" + strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ", ")
}
