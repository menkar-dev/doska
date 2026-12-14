package issue

import "context"

// LinkTarget — задача глазами правила связей: проект и признак архива.
type LinkTarget struct {
	Project  string
	Archived bool
}

// TypeFacts — окрестность задачи для правил типов: её тип, родитель и дети по типам (по возрастанию номера).
type TypeFacts struct {
	Type       string
	Parent     int64
	ParentType string
	Kids       map[string][]int64
}

// LinkRepo — чтения таблицы связей; правил нет.
type LinkRepo interface {
	LinkExists(ctx context.Context, kind string, src, dst int64) (bool, error)
	// LinkedFrom — концы рёбер kind, исходящих из src.
	LinkedFrom(ctx context.Context, kind string, src int64) ([]int64, error)
	TypeFacts(ctx context.Context, id int64) (TypeFacts, error)
}

// LinkTx — репозиторий над единицей работы: чтения видят её записи; пишет только таблицу связей.
type LinkTx interface {
	LinkRepo
	InsertLink(ctx context.Context, kind string, src, dst int64) error
	// DeleteLink удаляет ребро; false — такого не было.
	DeleteLink(ctx context.Context, kind string, src, dst int64) (bool, error)
}

// LinkTaskReads — чтения задач, на которых решают правила связей; они в репозитории задач.
type LinkTaskReads interface {
	TaskLabel(ctx context.Context, id int64) string
	// ParentOf — родитель по связи parent; 0, если его нет.
	ParentOf(ctx context.Context, id int64) (int64, error)
	// LinkTarget — задача есть (иначе NotFound) и в каком она проекте.
	LinkTarget(ctx context.Context, id int64) (LinkTarget, error)
	// Category — категория статуса задачи.
	Category(ctx context.Context, id int64) (string, error)
	OpenBlockers(ctx context.Context, id int64) ([]int64, error)
}

// LinkScope — то, на чём решают правила связей внутри единицы работы: события журнала обеих сторон, чтения задач
// и репозиторий связей.
type LinkScope interface {
	Sink
	LinkTaskReads
	LinkTx
}
