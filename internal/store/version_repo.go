package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/menkar-dev/doska/internal/issue"
)

const versionCols = `v.id, v.project, v.name, v.description, v.start_date, v.release_date, v.status, v.released_at,
	(SELECT COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE t.fix_version = v.id AND st.category <> 'cancelled'),
	(SELECT COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE t.fix_version = v.id AND st.category = 'done'),
	(SELECT COALESCE(SUM(t.points), 0) FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE t.fix_version = v.id AND st.category <> 'cancelled'),
	(SELECT COALESCE(SUM(t.points), 0) FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE t.fix_version = v.id AND st.category = 'done'),
	(SELECT COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE t.fix_version = v.id AND st.category <> 'cancelled' AND t.points IS NULL)`

// Порядок версий: по дате выпуска (без даты — в конце), затем по заведению.
const (
	versionsFrom    = `SELECT ` + versionCols + ` FROM versions v WHERE `
	versionOrder    = ` ORDER BY v.release_date IS NULL, v.release_date, v.id`
	qVersionByID    = versionsFrom + `v.id = ?` + versionOrder
	qVersionsAll    = versionsFrom + `v.project = ?` + versionOrder
	qVersionsOpen   = versionsFrom + `v.project = ? AND v.status = 'unreleased'` + versionOrder
	qVersionsExcept = versionsFrom + `v.project = ? AND v.status = 'unreleased' AND v.id <> ?` + versionOrder
)

// versionRepo — чтения версий: запросы и сборка модели, правил нет. Записей у него нет по типу: пишет только
// versionTx.
type versionRepo struct{ q Querier }

// versionTx — репозиторий над транзакцией единицы работы: чтения видят её записи, записи идут в неё.
type versionTx struct {
	versionRepo
	tx    *sql.Tx
	stamp func() string
}

var (
	_ issue.VersionRepo = versionRepo{}
	_ issue.VersionTx   = versionTx{}
)

// VersionRepo — чтения версий для сервисного слоя.
func (s *Store) VersionRepo() issue.VersionRepo { return versionRepo{q: s.DB} }

func scanVersions(rows *sql.Rows, err error) ([]*issue.Version, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*issue.Version{}
	for rows.Next() {
		var v issue.Version
		var start, rel, at sql.NullString
		if err := rows.Scan(&v.ID, &v.Project, &v.Name, &v.Description, &start, &rel, &v.Status, &at,
			&v.Tasks, &v.Done, &v.Points, &v.DonePoints, &v.Unestimated); err != nil {
			return nil, err
		}
		v.StartDate, v.ReleaseDate, v.ReleasedAt = start.String, rel.String, at.String
		v.Open = v.Tasks - v.Done
		out = append(out, &v)
	}
	return out, rows.Err()
}

func (r versionRepo) Version(ctx context.Context, id int64) (*issue.Version, bool, error) {
	vs, err := scanVersions(r.q.QueryContext(ctx, qVersionByID, id))
	if err != nil || len(vs) == 0 {
		return nil, false, err
	}
	return vs[0], true, nil
}

func (r versionRepo) Versions(ctx context.Context, project string, released bool) ([]*issue.Version, error) {
	if released {
		return scanVersions(r.q.QueryContext(ctx, qVersionsAll, project))
	}
	return scanVersions(r.q.QueryContext(ctx, qVersionsOpen, project))
}

func (r versionRepo) UnreleasedVersions(ctx context.Context, project string, except int64) ([]*issue.Version, error) {
	return scanVersions(r.q.QueryContext(ctx, qVersionsExcept, project, except))
}

func (r versionRepo) VersionByNumber(ctx context.Context, id int64) (string, bool, error) {
	var project string
	err := r.q.QueryRowContext(ctx, `SELECT project FROM versions WHERE id = ?`, id).Scan(&project)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return project, err == nil, err
}

func (r versionRepo) VersionByName(ctx context.Context, project, name string) (int64, bool, error) {
	var id int64
	err := r.q.QueryRowContext(ctx, `SELECT id FROM versions WHERE project = ? AND name = ?`, project, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

func (r versionRepo) OpenVersionNames(ctx context.Context, project string) ([]string, error) {
	return StringList(ctx, r.q, `SELECT name FROM versions WHERE project = ? AND status = 'unreleased' ORDER BY release_date IS NULL, release_date, id`, project)
}

func (r versionRepo) VersionHead(ctx context.Context, id int64) (name, status string, err error) {
	err = r.q.QueryRowContext(ctx, `SELECT name, status FROM versions WHERE id = ?`, id).Scan(&name, &status)
	return name, status, err
}

func (r versionRepo) VersionNameTaken(ctx context.Context, project, name string, except int64) (bool, error) {
	var n int
	if err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM versions WHERE project = ? AND name = ? AND id <> ?`, project, name, except).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

func (r versionRepo) VersionTasks(ctx context.Context, id int64, openOnly bool) ([]issue.Ref, error) {
	if openOnly {
		return refsTx(ctx, r.q, `t.fix_version = ? AND st.category NOT IN ('done', 'cancelled')`, id)
	}
	return refsTx(ctx, r.q, `t.fix_version = ?`, id)
}

// versionName — имя версии для журнала задачи; «—», если версии не прочитать.
func (r versionRepo) versionName(ctx context.Context, id int64) string {
	name := "—"
	r.q.QueryRowContext(ctx, `SELECT name FROM versions WHERE id = ?`, id).Scan(&name)
	return name
}

func (r versionTx) InsertVersion(ctx context.Context, project, name, description, start, release string) (int64, error) {
	return InsertID(ctx, r.tx, `INSERT INTO versions(project, name, description, start_date, release_date, created_at)
		VALUES (?,?,?,?,?,?)`, project, name, description, nullStr(start), nullStr(release), r.stamp())
}

func (r versionTx) SaveVersion(ctx context.Context, id int64, name, description, start, release string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE versions SET name = ?, description = ?, start_date = ?, release_date = ? WHERE id = ?`,
		name, description, nullStr(start), nullStr(release), id)
	return err
}

func (r versionTx) MarkReleased(ctx context.Context, id int64, releaseDate string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE versions SET status = 'released', released_at = ?, release_date = ? WHERE id = ?`,
		r.stamp(), releaseDate, id)
	return err
}

func (r versionTx) MarkUnreleased(ctx context.Context, id int64) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE versions SET status = 'unreleased', released_at = NULL WHERE id = ?`, id)
	return err
}

func (r versionTx) RemoveVersion(ctx context.Context, id int64) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM versions WHERE id = ?`, id)
	return err
}
