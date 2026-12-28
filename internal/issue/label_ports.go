package issue

import "context"

type LabelRepo interface {
	Labels(ctx context.Context) ([]*Label, error)
	Label(ctx context.Context, key string) (l *Label, found bool, err error)
	LabelKeys(ctx context.Context) ([]string, error)
	// LabelNames — ключ и имя каждой метки: имя занято без учёта регистра (в Go: lower() SQLite понимает
	// только ASCII, а имена у нас русские).
	LabelNames(ctx context.Context) ([]Label, error)
	// LabelTasks — задачи с меткой: archived=false — живых проектов, true — архивных.
	LabelTasks(ctx context.Context, key string, archived bool) ([]int64, error)
}

type LabelTx interface {
	LabelRepo
	InsertLabel(ctx context.Context, key, name, color, description string) error
	// InsertQuickLabel заводит метку «на лету» из правки задачи: имя равно ключу.
	InsertQuickLabel(ctx context.Context, key string) error
	SaveLabel(ctx context.Context, key, name, color, description string) error
	RemoveLabel(ctx context.Context, key string) error
}

// LabelTaskOps — записи домена задач, которые нужны слиянию и удалению метки; уйдут вместе с доменом задач.
type LabelTaskOps interface {
	Retag(ctx context.Context, task int64, from, into string) error
	RemoveTag(ctx context.Context, task int64, tag string) error
}
