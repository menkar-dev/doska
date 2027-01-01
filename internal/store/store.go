package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/workflow"
)

var PointScale = issue.PointScale

const (
	TimeLayout = issue.TimeLayout
	DateLayout = issue.DateLayout

	maxTitle = issue.MaxTitle
	MaxText  = issue.MaxText
)

// Set by package jql at init: the field registry lives above the store.
var (
	// CompileRuleJQL is for the query of a rule in one project.
	CompileRuleJQL = func(context.Context, Querier, string, []string, time.Time) (*JQLQuery, error) {
		panic(hookUnset("CompileRuleJQL", "rule_query.go"))
	}
	CompileJQL = func(context.Context, Querier, string, time.Time) (*JQLQuery, error) {
		panic(hookUnset("CompileJQL", "jql.go"))
	}
	RewriteJQLStatuses = func(context.Context, Querier, string, time.Time, bool) (string, error) {
		panic(hookUnset("RewriteJQLStatuses", "status_rewrite.go"))
	}
	// sight maps a status number to the visible one of the same key (0 if none) and tells whether it exists.
	// An error means the query relies on something invisible.
	NarrowJQLStatuses = func(_ context.Context, _ Querier, _ string, _ time.Time, sight func(int64) (int64, bool)) (string, JQLFacts, error) {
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
	// the fields the page shows, in order; nil while it is the built-in screen
	Screen []string
	// the resolved screen of the project and type
	Resolved issue.Screen
}

type (
	Filter  = issue.TaskFilter
	Summary = issue.Summary
)

var Summarize = issue.Summarize

type StatusPoints = issue.StatusPoints

type Store struct {
	DB *sql.DB
	// The cycle check and the insert of a link must see the same state.
	mu           sync.Mutex
	Now          func() time.Time
	archiveAfter time.Duration
	Files        *Files
	BoardURL     string // public address for the rules of extensions, "" if not set
	rules        issue.RuleSource
	session      issue.RuleRun // of the write holding mu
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

// a blocks link whose blocker (src) is not in a closed category yet
const (
	linkBlocks          = "blocks"
	closedCategoriesSQL = `'done', 'cancelled'`
	// Old queries read `status = blocked` as "has open blockers". A real status with that key takes precedence.
	LegacyBlockedKey = "blocked"
)

const OpenBlockerSQL = `EXISTS (SELECT 1 FROM task_links l JOIN task_state bs ON bs.task_id = l.src
	WHERE l.kind = '` + linkBlocks + `' AND l.dst = t.id AND bs.category NOT IN (` + closedCategoriesSQL + `))`

// Must match scoreOrderSQL.
func scoreOf(value, points int) float64 {
	sc := float64(value) / float64(points)
	return float64(int(sc*100+0.5)) / 100
}

const scoreOrderSQL = `(t.value IS NULL OR t.points IS NULL), CAST(t.value AS REAL) / t.points DESC`

// col and v are lower case. LIKE ... ESCAPE is the only form that uses the trigram GIN index.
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
