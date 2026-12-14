package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Репозиторий сценариев настроек доски: проекты, метки, настройки проекта. Читает и
// пишет строки, решений в нём нет — они в internal/issue (projects.go, labels.go, settings.go).

// AdminRepo — порт сценариев настроек над единицей работы хранилища.
func (s *Store) AdminRepo() issue.AdminRepo { return adminRepo{s} }

type adminRepo struct{ s *Store }

func (r adminRepo) RequireAdmin(ctx context.Context) error { return issue.RequireAdmin(IsAdmin(ctx)) }

func (r adminRepo) Reads() issue.AdminReads {
	return adminUnit{newIssueTx(r.s, nil), r.s.DB}
}

func (r adminRepo) HasBackup() bool { return r.s.Snapshot != nil }

func (r adminRepo) Backup(ctx context.Context) error { return r.s.Snapshot(ctx) }

func (r adminRepo) Write(ctx context.Context, fn func(issue.AdminTx) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(adminUnit{newIssueTx(r.s, tx), tx}) })
}

// adminUnit — единица работы настроек; Emit и Stamp берёт у issueTx. Чтение вне единицы — тот же тип над
// базой (tx пуст), поэтому чтения идут через q, записи — через tx.
type adminUnit struct {
	issueTx
	q Querier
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

// Версии: репозиторий — versionRepo/versionTx (version_repo.go); здесь записи домена задач.

func (u adminUnit) Versions() issue.VersionReader { return versionRepo{q: u.q} }

func (u adminUnit) VersionTx() issue.VersionTx { return versionTx{versionRepo{u.q}, u.tx, u.s.Stamp} }

func (u adminUnit) SetTaskVersion(ctx context.Context, task int64, to *int64) error {
	_, err := u.tx.ExecContext(ctx, `UPDATE tasks SET fix_version = ?, updated_at = ? WHERE id = ?`, to, u.s.Stamp(), task)
	return err
}

func (u adminUnit) ClearVersion(ctx context.Context, id int64) error {
	_, err := u.tx.ExecContext(ctx, `UPDATE tasks SET fix_version = NULL WHERE fix_version = ?`, id)
	return err
}

// FilterTx — репозиторий фильтров над транзакцией единицы работы.
func (u adminUnit) FilterTx() issue.FilterTx {
	return filterTx{filterRepo{q: u.q, dialect: u.s.Dialect, now: func() time.Time { return u.s.Now() }}, u.tx, u.s.Stamp}
}

func (u adminUnit) WorkflowTx() issue.WorkflowTx {
	return workflowTx{workflowRepo{u.q}, u.tx, u.s.Stamp}
}

func (u adminUnit) ClosedSprintOf(ctx context.Context, task int64) (string, bool, error) {
	var name string
	err := u.q.QueryRowContext(ctx, `SELECT sp.name FROM tasks t JOIN sprints sp ON sp.id = t.sprint WHERE t.id = ? AND sp.state = 'closed'`, task).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return name, err == nil, err
}

func (u adminUnit) SetStatus(ctx context.Context, task int64, status string, doneAt *string) error {
	var done any
	if doneAt != nil {
		done = *doneAt
	}
	_, err := u.tx.ExecContext(ctx, `UPDATE tasks SET status = ?, done_at = ?, updated_at = ? WHERE id = ?`, status, done, u.s.Stamp(), task)
	return err
}

func (u adminUnit) DetachSprint(ctx context.Context, task int64) error {
	_, err := u.tx.ExecContext(ctx, `UPDATE tasks SET sprint = NULL WHERE id = ?`, task)
	return err
}

func (u adminUnit) Step(name string) error {
	if migrationHook != nil {
		return migrationHook(name)
	}
	return nil
}

// Метки: репозиторий — labelRepo/labelTx (label_repo.go); здесь записи домена задач.

func (u adminUnit) LabelTx() issue.LabelTx { return labelTx{labelRepo{u.q}, u.tx, u.s.Stamp} }

func (u adminUnit) Retag(ctx context.Context, task int64, from, into string) error {
	if _, err := u.tx.ExecContext(ctx, `INSERT INTO task_tags(task_id, tag) VALUES (?, ?) ON CONFLICT DO NOTHING`, task, into); err != nil {
		return err
	}
	_, err := u.tx.ExecContext(ctx, `DELETE FROM task_tags WHERE task_id = ? AND tag = ?`, task, from)
	return err
}

func (u adminUnit) RemoveTag(ctx context.Context, task int64, tag string) error {
	_, err := u.tx.ExecContext(ctx, `DELETE FROM task_tags WHERE task_id = ? AND tag = ?`, task, tag)
	return err
}

// Задачи проекта: история ключей и каскад удаления (ProjectTaskOps).

func (u adminUnit) RetireKeys(ctx context.Context, project, prefix string) error {
	_, err := u.tx.ExecContext(ctx, `INSERT INTO task_keys(key, task_id)
		SELECT ? || '-' || seq, id FROM tasks WHERE project = ? AND seq IS NOT NULL ON CONFLICT DO NOTHING`, prefix, project)
	return err
}

// RemoveProjectTasks — каскад удаления проекта: его задачи уходят с ним одной транзакцией.
func (u adminUnit) RemoveProjectTasks(ctx context.Context, key string) error {
	_, err := u.tx.ExecContext(ctx, `DELETE FROM tasks WHERE project = ?`, key)
	return err
}
