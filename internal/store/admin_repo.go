package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Репозиторий сценариев настроек доски: проекты, метки, настройки проекта. Читает и
// пишет строки, решений в нём нет — они в internal/issue (projects.go, labels.go, settings.go).

// AdminRepo — порт сценариев настроек над единицей работы хранилища.
func (s *Store) AdminRepo() issue.AdminRepo { return adminRepo{s} }

type adminRepo struct{ s *Store }

func (r adminRepo) RequireAdmin(ctx context.Context) error { return issue.RequireWriterAdmin(ctx) }

func (r adminRepo) Reads() issue.AdminReads {
	return adminUnit{s: r.s, q: r.s.DB}
}

func (r adminRepo) HasBackup() bool { return r.s.Snapshot != nil }

func (r adminRepo) Backup(ctx context.Context) error { return r.s.Snapshot(ctx) }

func (r adminRepo) Write(ctx context.Context, fn func(issue.AdminTx) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(adminUnit{s: r.s, tx: tx, q: tx}) })
}

// adminUnit — единица работы настроек: раздаёт репозитории доменов над одной транзакцией. Чтение вне единицы — тот же
// тип над базой (tx пуст), поэтому чтения идут через q, записи — через tx. Записи в задачах — taskTx.
type adminUnit struct {
	s  *Store
	tx *sql.Tx
	q  Querier
}

func (u adminUnit) tasks() taskTx { return u.s.taskTx(u.q, u.tx) }

func (u adminUnit) Stamp() string { return u.s.Stamp() }

func (u adminUnit) Emit(ctx context.Context, e issue.Event) error {
	return u.s.effects(u.tx).Emit(ctx, e)
}

func (u adminUnit) Today() string { return u.s.Today() }

func (u adminUnit) Audit(ctx context.Context, author, subject string, e i18n.M) error {
	return u.s.auditTx(u.tx).Audit(ctx, author, subject, e)
}

// ProjectState и OpenProjectKeys — чтения проектов для правил записи задачи; остальное — projectRepo.
func (u adminUnit) ProjectState(ctx context.Context, key string) (archived, found bool, err error) {
	return u.projectRepo().ProjectState(ctx, key)
}

func (u adminUnit) OpenProjectKeys(ctx context.Context) ([]string, error) {
	return u.projectRepo().OpenProjectKeys(ctx)
}

func (u adminUnit) projectRepo() projectRepo { return projectRepo{q: u.q, d: u.s.Dialect} }

// ProjectTx — репозиторий проектов над транзакцией единицы работы.
func (u adminUnit) ProjectTx() issue.ProjectTx { return projectTx{u.projectRepo(), u.tx, u.s.Stamp} }

// ImportTx — репозиторий импорта над транзакцией единицы работы.
func (u adminUnit) ImportTx() issue.ImportTx { return importTx{importReads{u.s, u.q}, u.tx} }

// Версии: репозиторий — versionRepo/versionTx (version_repo.go); записи в задачах — taskTx.

func (u adminUnit) VersionTx() issue.VersionTx { return versionTx{versionRepo{u.q}, u.tx, u.s.Stamp} }

func (u adminUnit) SetTaskVersion(ctx context.Context, task int64, to *int64) error {
	return u.tasks().SetTaskVersion(ctx, task, to)
}

func (u adminUnit) ClearVersion(ctx context.Context, id int64) error {
	return u.tasks().ClearVersion(ctx, id)
}

// FilterTx — репозиторий фильтров над транзакцией единицы работы.
func (u adminUnit) FilterTx() issue.FilterTx {
	return filterTx{filterRepo{q: u.q, dialect: u.s.Dialect, now: func() time.Time { return u.s.Now() }}, u.tx, u.s.Stamp}
}

func (u adminUnit) WorkflowTx() issue.WorkflowTx {
	return workflowTx{workflowRepo{u.q}, u.tx, u.s.Stamp}
}

func (u adminUnit) ClosedSprintOf(ctx context.Context, task int64) (string, bool, error) {
	return u.tasks().ClosedSprintOf(ctx, task)
}

func (u adminUnit) RemapStatuses(ctx context.Context, project string, from, to int64) error {
	return u.tasks().RemapStatuses(ctx, project, from, to)
}

func (u adminUnit) SetStatus(ctx context.Context, task int64, status string, doneAt *string) error {
	return u.tasks().SetStatus(ctx, task, status, doneAt)
}

func (u adminUnit) DetachSprint(ctx context.Context, task int64) error {
	return u.tasks().DetachSprint(ctx, task)
}

func (u adminUnit) Step(name string) error {
	if migrationHook != nil {
		return migrationHook(name)
	}
	return nil
}

// Метки: репозиторий — labelRepo/labelTx (label_repo.go); записи в задачах — taskTx.

func (u adminUnit) LabelTx() issue.LabelTx { return labelTx{labelRepo{u.q}, u.tx, u.s.Stamp} }

func (u adminUnit) Retag(ctx context.Context, task int64, from, into string) error {
	return u.tasks().Retag(ctx, task, from, into)
}

func (u adminUnit) RemoveTag(ctx context.Context, task int64, tag string) error {
	return u.tasks().RemoveTag(ctx, task, tag)
}

// Задачи проекта: история ключей и каскад удаления (ProjectTaskOps).

func (u adminUnit) RetireKeys(ctx context.Context, project, prefix string) error {
	return u.tasks().RetireKeys(ctx, project, prefix)
}

// RemoveProjectTasks — каскад удаления проекта: его задачи уходят с ним одной транзакцией.
func (u adminUnit) RemoveProjectTasks(ctx context.Context, key string) error {
	return u.tasks().RemoveProjectTasks(ctx, key)
}

func (u adminUnit) DemoTx() issue.DemoTx { return demoTx{s: u.s, tx: u.tx} }
