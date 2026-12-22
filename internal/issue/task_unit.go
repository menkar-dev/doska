package issue

import (
	"context"
	"reflect"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// TaskTx — репозиторий задач внутри единицы работы: пишет только tasks и свои таблицы задачи (task_tags, task_keys),
// решений в нём нет. Записи, которые другие домены делают в задачах, лежат здесь же и названы по тем доменам.
type TaskTx interface {
	// Чтения единицы работы: на них решают правка, создание, перенос и пакет.
	RefReads
	Current(ctx context.Context, id int64) (*State, error)
	// Snapshot — задача «до» с вычисляемыми полями; Preview — задачи «после» пробного прогона из той же транзакции.
	Snapshot(ctx context.Context, id int64) (*Task, error)
	Preview(ctx context.Context, ids []int64) ([]*Task, error)
	Tags(ctx context.Context, id int64) ([]string, error)
	// ParentOf — родитель по связи parent; 0, если его нет.
	ParentOf(ctx context.Context, id int64) (int64, error)
	// LastAuthor — автор последней записи журнала задачи; пусто, если её нет.
	LastAuthor(ctx context.Context, id int64) string
	// TaskLabel — «KEY «название»» или «#номер» для сообщений.
	TaskLabel(ctx context.Context, id int64) string
	DefaultChildType(ctx context.Context, parent int64) (string, error)
	// SprintOf — спринт задачи (found == false — задачи нет).
	SprintOf(ctx context.Context, id int64) (sprint *int64, found bool, err error)
	// NextRank — ранг в конец бэклога; NeighborRank — ближайший ранг ниже (below) или выше rank, кроме except; пусто — соседа нет.
	NextRank(ctx context.Context) (string, error)
	NeighborRank(ctx context.Context, rank string, except int64, below bool) (string, error)

	// Записи.
	Insert(ctx context.Context, r Row) (int64, error)
	Save(ctx context.Context, id int64, s State) error
	// Touch сдвигает updated_at: правка была, но полей не изменила.
	Touch(ctx context.Context, id int64) error
	// SetRank пишет ранг и сдвигает updated_at; Rebalance пересчитывает ранги всей доски.
	SetRank(ctx context.Context, id int64, rank string) error
	Rebalance(ctx context.Context) error
	AddTags(ctx context.Context, id int64, tags []string) error
	ReplaceTags(ctx context.Context, id int64, tags []string) error
	// RememberKey кладёт прежний ключ в task_keys: он находит задачу и после переноса.
	RememberKey(ctx context.Context, key string, id int64) error
	// Savepoint открывает единственную точку сохранения задачи пакета: Rollback откатывает к ней, Release снимает.
	Savepoint(ctx context.Context) error
	RollbackToSavepoint(ctx context.Context) error
	ReleaseSavepoint(ctx context.Context) error

	// Чтения для правил связей.
	LinkTaskReads

	// Записи по просьбе других доменов: процессы, версии, проекты, метки, учёт времени, спринты.
	MoveOps
	VersionTaskOps
	ProjectTaskOps
	LabelTaskOps
	WorklogTaskOps
	SprintTaskTx
}

// SprintTaskTx — записи в задачах для сценариев спринта. Отдельное имя SetSprintStatus: SetStatus переезда процесса
// пишет ещё метку закрытия и updated_at, а здесь — только статус.
type SprintTaskTx interface {
	// TaskProject — проект задачи для события журнала; нет задачи — ошибка чтения.
	TaskProject(ctx context.Context, task int64) (string, error)
	// MoveTask переносит задачу в спринт (nil — в бэклог) и сдвигает updated_at.
	MoveTask(ctx context.Context, task int64, to *int64) error
	SetSprintStatus(ctx context.Context, task int64, status string) error
	// DetachAll выводит все задачи из спринта.
	DetachAll(ctx context.Context, sprint int64) error
}

// ProjectNumbers — чтения проекта и сквозной номер его задач.
type ProjectNumbers interface {
	ProjectReader
	// NextSeq выдаёт следующий номер задачи в проекте; пустой проект — без номера.
	NextSeq(ctx context.Context, project string) (*int64, error)
	// KeyOf — ключ задачи в проекте по номеру: префикс проекта и номер.
	KeyOf(ctx context.Context, project string, seq *int64) (string, error)
}

// VersionNames — версии: разбор ссылки и имя для журнала.
type VersionNames interface {
	VersionReader
	// VersionName — имя версии для журнала; «—», если версии не прочитать.
	VersionName(ctx context.Context, id int64) string
}

// TaskSprints — чтения спринтов, на которых решает запись задачи.
type TaskSprints interface {
	SprintRefReads
	SprintName(ctx context.Context, id int64) string
	// SprintLoads — незакрытые спринты: номер → SP и число задач.
	SprintLoads(ctx context.Context) (map[int64]Load, error)
	// SprintHead — имя, состояние, ёмкость спринта и velocity.
	SprintHead(ctx context.Context, id int64) (SprintHead, error)
}

// TaskUnit — единица работы записи задач: раздаёт репозитории доменов над одной транзакцией, как EntityManager.
// Своих запросов и решений у неё нет.
type TaskUnit interface {
	// Sink — события записи (журнал, упоминания, блокеры, уведомления) в той же транзакции.
	Sink
	Tasks() TaskTx
	Workflows() WorkflowReader
	Projects() ProjectNumbers
	Versions() VersionNames
	Sprints() TaskSprints
	Labels() LabelTx
	Links() LinkTx
	Checklists() Lists
	Audit(ctx context.Context, author, subject string, e i18n.M) error
	Stamp() string
}

// TaskUnits — граница транзакции записи задач.
type TaskUnits interface {
	Write(ctx context.Context, fn func(TaskUnit) error) error
}

// unitRules — чтения правил записи задачи над репозиториями единицы работы.
type unitRules struct{ u TaskUnit }

// UnitRules — правила записи задачи над единицей работы: можно ли писать в проект, какая версия, спринт, задача и метки.
func UnitRules(u TaskUnit) Rules { return Rules{R: unitRules{u}} }

func (r unitRules) ProjectState(ctx context.Context, key string) (bool, bool, error) {
	return r.u.Projects().ProjectState(ctx, key)
}

func (r unitRules) OpenProjectKeys(ctx context.Context) ([]string, error) {
	return r.u.Projects().OpenProjectKeys(ctx)
}

func (r unitRules) Versions() VersionReader { return r.u.Versions() }

func (r unitRules) TaskBySeq(ctx context.Context, prefix string, seq int64) (int64, bool, error) {
	return r.u.Tasks().TaskBySeq(ctx, prefix, seq)
}

func (r unitRules) TaskByOldKey(ctx context.Context, key string) (int64, bool, error) {
	return r.u.Tasks().TaskByOldKey(ctx, key)
}

func (r unitRules) ActiveSprint(ctx context.Context) (int64, string, bool, error) {
	return r.u.Sprints().ActiveSprint(ctx)
}

func (r unitRules) NextSprint(ctx context.Context) (int64, string, bool, error) {
	return r.u.Sprints().NextSprint(ctx)
}

func (r unitRules) SprintByID(ctx context.Context, id int64) (string, bool, error) {
	return r.u.Sprints().SprintByID(ctx, id)
}

func (r unitRules) SprintByName(ctx context.Context, name string) (int64, string, bool, error) {
	return r.u.Sprints().SprintByName(ctx, name)
}

func (r unitRules) OpenSprintNames(ctx context.Context) []string {
	return r.u.Sprints().OpenSprintNames(ctx)
}

func (r unitRules) LabelTx() LabelTx { return r.u.Labels() }

func (r unitRules) Audit(ctx context.Context, author, subject string, e i18n.M) error {
	return r.u.Audit(ctx, author, subject, e)
}

// scope — Tx сценариев создания, правки, переноса и пакета, собранный из репозиториев единицы работы.
type scope struct {
	TaskTx
	Rules
	WorkflowReader
	Sink
	LinkTx
	Lists
	u TaskUnit
}

// NewScope собирает Tx из единицы работы: ни запросов, ни решений в нём нет, только раздача по репозиториям.
func NewScope(u TaskUnit) Tx {
	return scope{TaskTx: u.Tasks(), Rules: UnitRules(u), WorkflowReader: u.Workflows(), Sink: u, LinkTx: u.Links(), Lists: u.Checklists(), u: u}
}

func (s scope) ParentOf(ctx context.Context, id int64) (int64, error) {
	return s.TaskTx.ParentOf(ctx, id)
}

func (s scope) TaskLabel(ctx context.Context, id int64) string { return s.TaskTx.TaskLabel(ctx, id) }
func (s scope) Author(a string) string                         { return AuthorOr(a) }
func (s scope) Stamp() string                                  { return s.u.Stamp() }
func (s scope) RankOverflow(rank string) bool                  { return RankOverflow(rank) }

func (s scope) NextSeq(ctx context.Context, project string) (*int64, error) {
	return s.u.Projects().NextSeq(ctx, project)
}

func (s scope) KeyOf(ctx context.Context, project string, seq *int64) (string, error) {
	return s.u.Projects().KeyOf(ctx, project, seq)
}

func (s scope) VersionName(ctx context.Context, id int64) string {
	return s.u.Versions().VersionName(ctx, id)
}

func (s scope) SprintName(ctx context.Context, id int64) string {
	return s.u.Sprints().SprintName(ctx, id)
}

func (s scope) SprintLoads(ctx context.Context) (map[int64]Load, error) {
	return s.u.Sprints().SprintLoads(ctx)
}

func (s scope) SprintHead(ctx context.Context, id int64) (SprintHead, error) {
	return s.u.Sprints().SprintHead(ctx, id)
}

// TaskAccess — права на запись в задачи: правила над проектами и видимостью; решает принципал через ProjectRights.
type TaskAccess struct {
	Tasks  TaskProjects
	Rights ProjectRights
	// Resolve — номер видимой задачи по ссылке (родитель правки).
	Resolve func(ctx context.Context, ref string) (int64, error)
}

// project — запись с правом perm в проект (создание, перенос в него).
func (a TaskAccess) project(ctx context.Context, project, perm string) error {
	return a.Rights.Writer(ctx).Require(perm, project)
}

// CheckWrite — создание в проекте; родитель и блокирующие — связи, правка на их стороне.
func (a TaskAccess) CheckWrite(ctx context.Context, project string, parent int64, blockedBy []int64) error {
	if err := a.project(ctx, project, PermCreate); err != nil {
		return err
	}
	if parent != 0 {
		if err := CheckTask(ctx, a.Tasks, a.Rights, parent, PermEdit); err != nil {
			return err
		}
	}
	return a.CheckIDs(ctx, []string{PermEdit}, blockedBy...)
}

// CheckIDs — права perms на все перечисленные задачи; первая невидимая или без права отклоняет всё.
func (a TaskAccess) CheckIDs(ctx context.Context, perms []string, ids ...int64) error {
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if err := CheckTask(ctx, a.Tasks, a.Rights, id, perms...); err != nil {
			return err
		}
	}
	return nil
}

// CheckUpdate — права на правку задачи (PatchPerms), проект назначения и нового родителя.
func (a TaskAccess) CheckUpdate(ctx context.Context, id int64, p Patch) error {
	if err := CheckTask(ctx, a.Tasks, a.Rights, id, PatchPerms(p)...); err != nil {
		return err
	}
	return a.CheckTargets(ctx, p)
}

// CheckTargets — правка не должна дотянуться до того, чего пишущий не видит или не может писать: перенос требует
// create в проекте назначения, новый родитель — правки на его стороне. Отказ тот же, что у несуществующего.
func (a TaskAccess) CheckTargets(ctx context.Context, p Patch) error {
	if a.Rights.Writer(ctx) == nil {
		return nil
	}
	if p.Project != nil {
		if v := strings.TrimSpace(*p.Project); v != "" {
			if err := a.project(ctx, v, PermCreate); err != nil {
				return err
			}
		}
	}
	if p.Parent != nil && strings.TrimSpace(*p.Parent) != "" {
		id, err := a.Resolve(ctx, *p.Parent)
		if err != nil {
			return err
		}
		return CheckTask(ctx, a.Tasks, a.Rights, id, PermEdit)
	}
	return nil
}

// PatchPerms — права, которых требует правка: смена статуса — transition, комментарий при ней — comment,
// всё остальное (поля, перенос, спринт, родитель) — edit.
func PatchPerms(p Patch) []string {
	var out []string
	if p.Status != nil {
		out = append(out, PermTransition)
	}
	if strings.TrimSpace(p.Comment) != "" {
		out = append(out, PermComment)
	}
	q := p
	q.Status, q.Comment, q.Author, q.Reason, q.IfUpdatedAt, q.AckWarnings, q.LeaveStarted, q.CreateLabels = nil, "", "", "", "", false, false, false
	if !reflect.ValueOf(q).IsZero() || len(out) == 0 {
		out = append(out, PermEdit)
	}
	return out
}

// taskWriter — Repo сценариев: права из TaskAccess, транзакция из единиц работы.
type taskWriter struct {
	TaskAccess
	units TaskUnits
}

// NewRepo собирает Repo сценариев записи задач: права проверяет TaskAccess, единицу работы открывают units.
func NewRepo(units TaskUnits, acc TaskAccess) Repo { return taskWriter{acc, units} }

func (w taskWriter) Write(ctx context.Context, fn func(Tx) error) error {
	return w.units.Write(ctx, func(u TaskUnit) error { return fn(NewScope(u)) })
}

// PlanReads — чтения планирования вне единицы работы.
type PlanReads interface {
	// TaskRef — номер задачи по номеру или ключу из запроса.
	TaskRef(ctx context.Context, ref string) (int64, error)
	// Velocity — среднее «сделано» трёх последних закрытых спринтов.
	Velocity(ctx context.Context) (float64, error)
}

// BatchedTasks — задачи итога пакета: после пробного прогона они пришли из его транзакции, иначе перечитываются
// одним запросом в порядке ids.
func BatchedTasks(ctx context.Context, r TaskRepo, ids []int64, dry bool, out *BatchOut) ([]*Task, error) {
	if dry {
		return out.Preview, nil
	}
	got, err := r.List(ctx, TaskFilter{IDs: ids})
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]*Task, len(got))
	for _, t := range got {
		byID[t.ID] = t
	}
	res := make([]*Task, 0, len(ids))
	for _, id := range ids {
		if t := byID[id]; t != nil {
			res = append(res, t)
		}
	}
	return res, nil
}
