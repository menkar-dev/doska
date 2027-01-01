package issue

import "context"

type LinkTarget struct {
	Project  string
	Archived bool
}

// Children are in ascending number order.
type TypeFacts struct {
	Type       TaskType
	Parent     int64
	ParentType TaskType
	// standard types on offer, named by refusals
	Standard Types
	Kids     int
	SubKids  []int64
}

type LinkRepo interface {
	LinkExists(ctx context.Context, kind string, src, dst int64) (bool, error)
	LinkedFrom(ctx context.Context, kind string, src int64) ([]int64, error)
	TypeFacts(ctx context.Context, id int64) (TypeFacts, error)
}

// Writes the link table only.
type LinkTx interface {
	LinkRepo
	InsertLink(ctx context.Context, kind string, src, dst int64) error
	DeleteLink(ctx context.Context, kind string, src, dst int64) (bool, error)
}

type LinkTaskReads interface {
	TaskLabel(ctx context.Context, id int64) string
	// 0 means none.
	ParentOf(ctx context.Context, id int64) (int64, error)
	// NotFound if there is no such issue.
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
