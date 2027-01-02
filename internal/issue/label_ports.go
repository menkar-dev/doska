package issue

import "context"

type LabelRepo interface {
	Labels(ctx context.Context) ([]*Label, error)
	Label(ctx context.Context, key string) (l *Label, found bool, err error)
	LabelKeys(ctx context.Context) ([]string, error)
	// Names are unique ignoring case, compared in Go.
	LabelNames(ctx context.Context) ([]Label, error)
	// archived picks the issues of archived projects instead of the live ones.
	LabelTasks(ctx context.Context, key string, archived bool) ([]int64, error)
}

type LabelTx interface {
	LabelRepo
	InsertLabel(ctx context.Context, key, name, color, description string) error
	// The name equals the key.
	InsertQuickLabel(ctx context.Context, key string) error
	SaveLabel(ctx context.Context, key, name, color, description string) error
	RemoveLabel(ctx context.Context, key string) error
}

type LabelTaskOps interface {
	Retag(ctx context.Context, task int64, from, into string) error
	RemoveTag(ctx context.Context, task int64, tag string) error
}
