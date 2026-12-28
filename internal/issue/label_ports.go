package issue

import "context"

type LabelRepo interface {
	Labels(ctx context.Context) ([]*Label, error)
	Label(ctx context.Context, key string) (l *Label, found bool, err error)
	LabelKeys(ctx context.Context) ([]string, error)
	// Имя занято без учёта регистра; сравнение в Go: lower() SQLite понимает только ASCII.
	LabelNames(ctx context.Context) ([]Label, error)
	// archived — выбирает задачи архивных проектов вместо живых.
	LabelTasks(ctx context.Context, key string, archived bool) ([]int64, error)
}

type LabelTx interface {
	LabelRepo
	InsertLabel(ctx context.Context, key, name, color, description string) error
	// Имя равно ключу.
	InsertQuickLabel(ctx context.Context, key string) error
	SaveLabel(ctx context.Context, key, name, color, description string) error
	RemoveLabel(ctx context.Context, key string) error
}

type LabelTaskOps interface {
	Retag(ctx context.Context, task int64, from, into string) error
	RemoveTag(ctx context.Context, task int64, tag string) error
}
