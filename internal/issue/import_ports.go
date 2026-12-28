package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

// ImportedRec — задача, уже заведённая импортом.
type ImportedRec struct {
	Key, ID, Source string // ключ и числовой id в источнике
	Task            int64
	Type, Project   string // нынешние тип и проект задачи в Doska
	Seq             int64
}

// ImportVersion — версия проекта, какой она нужна импорту.
type ImportVersion struct {
	ID       int64
	Name     string
	Released bool
}

// ImportBlock — «Src блокирует Dst» на доске.
type ImportBlock struct{ Src, Dst int64 }

// ImportComment — комментарий импортированной задачи; At пуст — момент импорта.
type ImportComment struct{ Text, At string }

// ImportEntry — комментарий задачи, записываемый в журнал.
type ImportEntry struct {
	Task     int64
	Text, At string
}

// ImportReads — чтения, на которых строится план импорта. Предпросмотр и импорт читают одно и то же.
type ImportReads interface {
	WorkflowReader
	ProjectDetail(ctx context.Context, key string) (d ProjectDetail, found bool, err error)
	UsedPrefixes(ctx context.Context, key string) (others, retired []string, err error)
	PrefixOwner(ctx context.Context, prefix, except string) (key string, found bool)
	// NextNumber — номер, который получит следующая задача проекта.
	NextNumber(ctx context.Context, project string) (int64, error)
	// TakenNumbers — номера проекта, занятые задачами и прежними ключами с этим префиксом.
	TakenNumbers(ctx context.Context, project, prefix string) (map[int64]bool, error)
	Users(ctx context.Context) ([]*User, error)
	LabelNames(ctx context.Context) ([]Label, error)
	// Imported — задачи, импортированные в проект или лежащие в нём теперь; лежащие в нём — последними.
	Imported(ctx context.Context, project string) ([]ImportedRec, error)
	ImportVersions(ctx context.Context, project string) ([]ImportVersion, error)
	BlockEdges(ctx context.Context) ([]ImportBlock, error)
	Stamp() string
}

// ImportRow — строка импортированной задачи: даты и статус из источника, а не «сейчас» и не бэклог.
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

// ImportRecord — след импорта задачи: по нему повторный импорт её пропускает.
type ImportRecord struct {
	Project, Source, Key, ID string
	Task                     int64
	// Hashes — отпечатки значений полей на момент импорта: по ним обновление отличит правку в Doska.
	Hashes string
}

// ImportTag — метка импортированной задачи.
type ImportTag struct {
	Task int64
	Tag  string
}

// ImportEvent — запись журнала о том, откуда задача.
type ImportEvent struct {
	Task  int64
	Event i18n.M
}

// KeyAlias — исходный ключ, по которому задачу будут находить.
type KeyAlias struct {
	Key  string
	Task int64
}

// ImportLink — строка task_links.
type ImportLink struct {
	Kind     string
	Src, Dst int64
}

// ImportTx — записи импорта внутри единицы работы настроек; задачи пишутся пачками.
type ImportTx interface {
	ImportReads
	NextRank(ctx context.Context) (string, error)
	// InsertImported пишет задачи без исполнителей (они назначаются после записей журнала) и отдаёт номера по порядку.
	InsertImported(ctx context.Context, rows []ImportRow) ([]int64, error)
	AddImportedTags(ctx context.Context, tags []ImportTag) error
	AppendImported(ctx context.Context, author string, events []ImportEvent) error
	SetImportedAssignee(ctx context.Context, who string, ids []int64) error
	RemoveImportWatchers(ctx context.Context, ids []int64) error
	RememberKeys(ctx context.Context, keys []KeyAlias) error
	RecordImports(ctx context.Context, rows []ImportRecord) error
	InsertImportedLinks(ctx context.Context, links []ImportLink) error
	// AppendImportedQuiet пишет события в журналы задач, никого не уведомляя.
	AppendImportedQuiet(ctx context.Context, author string, events []ImportEvent) error
	TaskLabel(ctx context.Context, id int64) string
	// AppendImportedComments пишет комментарии по порядку строк.
	AppendImportedComments(ctx context.Context, author string, comments []ImportEntry) error
	SetNextNumber(ctx context.Context, project string, n int64) error
	Rebalance(ctx context.Context) error
}
