package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

type ImportedRec struct {
	Key, ID, Source string
	Task            int64
	Type, Project   string // нынешние тип и проект на доске
	Seq             int64
}

type ImportVersion struct {
	ID       int64
	Name     string
	Released bool
}

type ImportBlock struct{ Src, Dst int64 }

// At пуст — момент импорта.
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
	// Номера, занятые задачами и прежними ключами с этим префиксом.
	TakenNumbers(ctx context.Context, project, prefix string) (map[int64]bool, error)
	Users(ctx context.Context) ([]*User, error)
	LabelNames(ctx context.Context) ([]Label, error)
	// Лежащие в проекте — последними.
	Imported(ctx context.Context, project string) ([]ImportedRec, error)
	ImportVersions(ctx context.Context, project string) ([]ImportVersion, error)
	BlockEdges(ctx context.Context) ([]ImportBlock, error)
	Stamp() string
}

type ImportRow struct {
	Title, Description, Project, Status string
	Priority                            int
	Due                                 string // пусто — NULL
	Points                              *int
	Rank, Type                          string
	Seq                                 int64
	Created, Updated, Done              string // Created и Updated заданы всегда; Done пусто — не закрыта
	Version                             int64  // 0 — без версии
}

type ImportRecord struct {
	Project, Source, Key, ID string
	Task                     int64
	// По ним обновление отличит правку в Doska.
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
	// Без исполнителей: они назначаются после записей журнала. Номера — по порядку.
	InsertImported(ctx context.Context, author string, rows []ImportRow) ([]int64, error)
	AddImportedTags(ctx context.Context, tags []ImportTag) error
	AppendImported(ctx context.Context, author string, events []ImportEvent) error
	SetImportedAssignee(ctx context.Context, who string, ids []int64) error
	RemoveImportWatchers(ctx context.Context, ids []int64) error
	RememberKeys(ctx context.Context, keys []KeyAlias) error
	RecordImports(ctx context.Context, rows []ImportRecord) error
	InsertImportedLinks(ctx context.Context, links []ImportLink) error
	// Никого не уведомляет.
	AppendImportedQuiet(ctx context.Context, author string, events []ImportEvent) error
	TaskLabel(ctx context.Context, id int64) string
	// По порядку строк.
	AppendImportedComments(ctx context.Context, author string, comments []ImportEntry) error
	SetNextNumber(ctx context.Context, project string, n int64) error
	Rebalance(ctx context.Context) error
}
