package issue

import "context"

// WorklogRepo — порт хранения учёта времени: чтения журнала работ, без правил. Видимость и права проверяет сервис.
type WorklogRepo interface {
	// Worklog — запись по номеру; found == false — такой нет.
	Worklog(ctx context.Context, id int64) (w *Worklog, found bool, err error)
	// TaskWorklogs — журнал работ задачи, свежие сверху.
	TaskWorklogs(ctx context.Context, task int64) ([]*Worklog, error)
}

// WorklogTx — репозиторий над единицей работы: чтения видят её записи; пишет только таблицу работ.
type WorklogTx interface {
	WorklogRepo
	InsertWorklog(ctx context.Context, task int64, author string, minutes int, day, comment string, delta *int) (int64, error)
	DeleteWorklog(ctx context.Context, id int64) error
}

// WorkTask — задача глазами учёта времени.
type WorkTask struct {
	Project  string
	Handle   string
	Archived bool
	// Remaining — остаток, явный или от оценки; Explicit — только явный.
	Remaining *int
	Explicit  *int
}

// WorklogTaskOps — чтение и запись домена задач, которые нужны учёту времени; уйдут вместе с доменом задач.
type WorklogTaskOps interface {
	WorkTask(ctx context.Context, id int64) (WorkTask, error)
	// SetRemaining пишет явный остаток (nil — снять) и сдвигает updated_at.
	SetRemaining(ctx context.Context, task int64, minutes *int) error
}

// WorklogUnit — единица работы учёта времени: репозиторий работ, записи задачи и журнал задачи.
type WorklogUnit interface {
	// Sink — запись журнала задачи о списанном и удалённом времени.
	Sink
	WorklogTaskOps
	WorklogTx() WorklogTx
}

// WorklogUnits — граница транзакции сценариев учёта времени.
type WorklogUnits interface {
	Write(ctx context.Context, fn func(WorklogUnit) error) error
}

// TaskProjects — проект задачи по номеру: права на задачу идут по нему.
type TaskProjects interface {
	ProjectOf(ctx context.Context, id int64) (project string, found bool, err error)
}

// ProjectRights — права читающего и пишущего. Scoped == false — чтения не фильтруются (токен, внутренний вызов);
// Writer == nil — записи не проверяются.
type ProjectRights interface {
	Scoped(ctx context.Context) bool
	CanSee(ctx context.Context, project string) bool
	Writer(ctx context.Context) *Principal
}
