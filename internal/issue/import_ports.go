package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

type ImportedRec struct {
	Key, ID, Source string
	Task            int64
	Type, Project   string // the current type and project on the board
	Seq             int64
}

type ImportVersion struct {
	ID       int64
	Name     string
	Released bool
}

type ImportBlock struct{ Src, Dst int64 }

// empty At is the moment of import.
type ImportComment struct{ Text, At string }

type ImportEntry struct {
	Task     int64
	Text, At string
}

type ImportReads interface {
	WorkflowReader
	TypeReads
	ProjectDetail(ctx context.Context, key string) (d ProjectDetail, found bool, err error)
	UsedPrefixes(ctx context.Context, key string) (others, retired []string, err error)
	PrefixOwner(ctx context.Context, prefix, except string) (key string, found bool)
	NextNumber(ctx context.Context, project string) (int64, error)
	// Numbers taken by issues and old keys with this prefix.
	TakenNumbers(ctx context.Context, project, prefix string) (map[int64]bool, error)
	Users(ctx context.Context) ([]*User, error)
	LabelNames(ctx context.Context) ([]Label, error)
	// Those that are in the project go last.
	Imported(ctx context.Context, project string) ([]ImportedRec, error)
	ImportVersions(ctx context.Context, project string) ([]ImportVersion, error)
	BlockEdges(ctx context.Context) ([]ImportBlock, error)
	Stamp() string
}

type ImportRow struct {
	Title, Description, Project, Status string
	Priority                            int
	Due                                 string // empty is stored as NULL
	Points                              *int
	Rank, Type                          string
	Seq                                 int64
	Created, Updated, Done              string // Created and Updated are always set; empty Done means not closed
	Version                             int64  // 0: no version
}

type ImportRecord struct {
	Project, Source, Key, ID string
	Task                     int64
	// An update uses them to tell an edit made in Doska.
	Hashes string
}

type ImportTag struct {
	Task int64
	Tag  string
}

type ImportEvent struct {
	Task  int64
	Event i18n.M
}

type KeyAlias struct {
	Key  string
	Task int64
}

type ImportLink struct {
	Kind     string
	Src, Dst int64
}

type ImportTx interface {
	ImportReads
	NextRank(ctx context.Context) (string, error)
	// Assignees are set after the log entries. Numbers come in row order.
	InsertImported(ctx context.Context, author string, rows []ImportRow) ([]int64, error)
	AddImportedTags(ctx context.Context, tags []ImportTag) error
	AppendImported(ctx context.Context, author string, events []ImportEvent) error
	SetImportedAssignee(ctx context.Context, who string, ids []int64) error
	RemoveImportWatchers(ctx context.Context, ids []int64) error
	RememberKeys(ctx context.Context, keys []KeyAlias) error
	RecordImports(ctx context.Context, rows []ImportRecord) error
	InsertImportedLinks(ctx context.Context, links []ImportLink) error
	// Notifies nobody.
	AppendImportedQuiet(ctx context.Context, author string, events []ImportEvent) error
	TaskLabel(ctx context.Context, id int64) string
	// In row order.
	AppendImportedComments(ctx context.Context, author string, comments []ImportEntry) error
	SetNextNumber(ctx context.Context, project string, n int64) error
	Rebalance(ctx context.Context) error
}
