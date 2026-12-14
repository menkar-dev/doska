package issue

import "context"

// VersionReader — узкие чтения, на которых версию находят по номеру или имени (задачи, сценарии версий).
type VersionReader interface {
	// VersionByNumber — проект версии с номером id; found == false, если такой версии нет.
	VersionByNumber(ctx context.Context, id int64) (project string, found bool, err error)
	// VersionByName — номер версии проекта с таким именем.
	VersionByName(ctx context.Context, project, name string) (id int64, found bool, err error)
	// OpenVersionNames — имена невыпущенных версий проекта в порядке выпуска.
	OpenVersionNames(ctx context.Context, project string) ([]string, error)
	// VersionHead — имя и статус версии; нет такой — sql.ErrNoRows.
	VersionHead(ctx context.Context, id int64) (name, status string, err error)
}

// VersionRepo — порт хранения версий: запросы и сборка модели, без правил.
type VersionRepo interface {
	VersionReader
	// Version — версия с прогрессом; found == false — такой нет.
	Version(ctx context.Context, id int64) (v *Version, found bool, err error)
	// Versions — версии проекта в порядке выпуска; released — и выпущенные.
	Versions(ctx context.Context, project string, released bool) ([]*Version, error)
	// UnreleasedVersions — невыпущенные версии проекта, кроме except, в порядке выпуска.
	UnreleasedVersions(ctx context.Context, project string, except int64) ([]*Version, error)
	VersionNameTaken(ctx context.Context, project, name string, except int64) (bool, error)
	// VersionTasks — задачи версии по номеру; openOnly — только незакрытые.
	VersionTasks(ctx context.Context, id int64, openOnly bool) ([]Ref, error)
}

// VersionTx — репозиторий над единицей работы: чтения в ней видят её записи; пустая дата — NULL.
type VersionTx interface {
	VersionRepo
	InsertVersion(ctx context.Context, project, name, description, start, release string) (int64, error)
	SaveVersion(ctx context.Context, id int64, name, description, start, release string) error
	MarkReleased(ctx context.Context, id int64, releaseDate string) error
	MarkUnreleased(ctx context.Context, id int64) error
	RemoveVersion(ctx context.Context, id int64) error
}

// VersionTaskOps — записи домена задач, которые нужны выпуску и удалению версии; уйдут вместе с доменом задач.
type VersionTaskOps interface {
	// SetTaskVersion ставит задаче версию (nil — снимает) и сдвигает updated_at.
	SetTaskVersion(ctx context.Context, task int64, to *int64) error
	// ClearVersion снимает версию со всех задач.
	ClearVersion(ctx context.Context, id int64) error
}
