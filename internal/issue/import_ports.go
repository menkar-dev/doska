package issue

import (
	"context"
)

// ImportedRec — задача, уже заведённая импортом в проект из этого источника.
type ImportedRec struct {
	Key, ID string // ключ и числовой id в источнике
	Task    int64
	Type    string // нынешний тип задачи в Doska
}

// ImportReads — чтения, на которых строится план импорта. Предпросмотр и импорт читают одно и то же.
type ImportReads interface {
	WorkflowReader
	ProjectDetail(ctx context.Context, key string) (d ProjectDetail, found bool, err error)
	UsedPrefixes(ctx context.Context, key string) (others, retired []string, err error)
	PrefixOwner(ctx context.Context, prefix, except string) (key string, found bool)
	// NextNumber — номер, который получит следующая задача проекта.
	NextNumber(ctx context.Context, project string) (int64, error)
	Users(ctx context.Context) ([]*User, error)
	LabelNames(ctx context.Context) ([]Label, error)
	Imported(ctx context.Context, project, source string) ([]ImportedRec, error)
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
}

// ImportRecord — след импорта задачи: по нему повторный импорт её пропускает.
type ImportRecord struct {
	Project, Source, Key, ID string
	Task                     int64
	// Hashes — отпечатки значений полей на момент импорта: по ним обновление отличит правку в Doska.
	Hashes string
}

// ImportTx — записи импорта внутри единицы работы настроек.
type ImportTx interface {
	ImportReads
	NextRank(ctx context.Context) (string, error)
	// InsertImported пишет задачу без исполнителя: он назначается после записи журнала (см. ImportIssue).
	InsertImported(ctx context.Context, r ImportRow) (int64, error)
	AddTags(ctx context.Context, id int64, tags []string) error
	SetImportedAssignee(ctx context.Context, id int64, who string) error
	RemoveWatchers(ctx context.Context, id int64) error
	RememberKey(ctx context.Context, key string, id int64) error
	RecordImport(ctx context.Context, r ImportRecord) error
	InsertLink(ctx context.Context, kind string, src, dst int64) error
	SetNextNumber(ctx context.Context, project string, n int64) error
	Rebalance(ctx context.Context) error
}
