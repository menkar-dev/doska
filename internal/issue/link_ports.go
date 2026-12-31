package issue

import "context"

type LinkTarget struct {
	Project  string
	Archived bool
}

// Дети — по возрастанию номера.
type TypeFacts struct {
	Type       TaskType
	Parent     int64
	ParentType TaskType
	// the types of the standard level on offer, for the refusals that name them
	Standard Types
	Kids       int
	// the children of the subtask level
	SubKids []int64
}

type LinkRepo interface {
	LinkExists(ctx context.Context, kind string, src, dst int64) (bool, error)
	LinkedFrom(ctx context.Context, kind string, src int64) ([]int64, error)
	TypeFacts(ctx context.Context, id int64) (TypeFacts, error)
}

// Пишет только таблицу связей.
type LinkTx interface {
	LinkRepo
	InsertLink(ctx context.Context, kind string, src, dst int64) error
	DeleteLink(ctx context.Context, kind string, src, dst int64) (bool, error)
}

type LinkTaskReads interface {
	TaskLabel(ctx context.Context, id int64) string
	// 0 — нет.
	ParentOf(ctx context.Context, id int64) (int64, error)
	// Нет задачи — NotFound.
	LinkTarget(ctx context.Context, id int64) (LinkTarget, error)
	Category(ctx context.Context, id int64) (string, error)
	OpenBlockers(ctx context.Context, id int64) ([]int64, error)
}

type LinkScope interface {
	Sink
	ValueReads
	Current(ctx context.Context, id int64) (*State, error)
	LinkTaskReads
	LinkTx
}
