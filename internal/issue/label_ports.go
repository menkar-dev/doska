package issue

import "context"

// LabelRepo — порт хранения меток: запросы и сборка модели, без правил.
type LabelRepo interface {
	// Labels — все метки по ключу, с числом задач.
	Labels(ctx context.Context) ([]*Label, error)
	// Label — метка по ключу, с числом задач; found == false — такой нет.
	Label(ctx context.Context, key string) (l *Label, found bool, err error)
	// LabelKeys — ключи всех меток по возрастанию.
	LabelKeys(ctx context.Context) ([]string, error)
	// LabelNames — ключ и имя каждой метки: имя занято без учёта регистра (в Go: lower() SQLite понимает
	// только ASCII, а имена у нас русские).
	LabelNames(ctx context.Context) ([]Label, error)
	// LabelTasks — задачи с меткой: archived=false — живых проектов, true — архивных.
	LabelTasks(ctx context.Context, key string, archived bool) ([]int64, error)
}

// LabelTx — репозиторий над единицей работы: чтения в ней видят её записи. Пишет только таблицу labels.
type LabelTx interface {
	LabelRepo
	// LabelSeen — есть ли метка (exists) и видна ли она пишущему (seen) по правилу LabelKeys.
	LabelSeen(ctx context.Context, key string) (exists, seen bool, err error)
	InsertLabel(ctx context.Context, key, name, color, description string) error
	// InsertQuickLabel заводит метку «на лету» из правки задачи: имя равно ключу.
	InsertQuickLabel(ctx context.Context, key string) error
	SaveLabel(ctx context.Context, key, name, color, description string) error
	RemoveLabel(ctx context.Context, key string) error
}

// LabelTaskOps — записи домена задач, которые нужны слиянию и удалению метки; уйдут вместе с доменом задач.
type LabelTaskOps interface {
	// Retag заменяет на задаче метку from на into; RemoveTag снимает метку.
	Retag(ctx context.Context, task int64, from, into string) error
	RemoveTag(ctx context.Context, task int64, tag string) error
}
