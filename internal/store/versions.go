package store

import (
	"context"
	"database/sql"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Релизы (версии проекта). У задачи не больше одной версии, и только своего проекта
// (держит и триггер в базе); перенос в другой проект её снимает. «Выпустить» требует
// выбрать, куда уходят незакрытые задачи: молча хвост не переезжает.

// Типы сценариев версий живут в internal/issue; здесь — те же имена для адаптеров и тестов.
type (
	Version       = issue.Version
	VersionInput  = issue.VersionInput
	ReleaseInput  = issue.ReleaseInput
	ReleaseResult = issue.ReleaseResult
)

const versionCols = `v.id, v.project, v.name, v.description, v.start_date, v.release_date, v.status, v.released_at,
	(SELECT COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE t.fix_version = v.id AND st.category <> 'cancelled'),
	(SELECT COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE t.fix_version = v.id AND st.category = 'done'),
	(SELECT COALESCE(SUM(t.points), 0) FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE t.fix_version = v.id AND st.category <> 'cancelled'),
	(SELECT COALESCE(SUM(t.points), 0) FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE t.fix_version = v.id AND st.category = 'done'),
	(SELECT COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id WHERE t.fix_version = v.id AND st.category <> 'cancelled' AND t.points IS NULL)`

// versionOrder — порядок версий: по дате выпуска (без даты — в конце), затем по заведению.
const versionOrder = ` ORDER BY v.release_date IS NULL, v.release_date, v.id`

func (s *Store) scanVersions(ctx context.Context, q Querier, where string, args ...any) ([]*Version, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+versionCols+` FROM versions v WHERE `+where+versionOrder, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Version{}
	today := s.Now().Format(DateLayout)
	for rows.Next() {
		var v Version
		var start, rel, at sql.NullString
		if err := rows.Scan(&v.ID, &v.Project, &v.Name, &v.Description, &start, &rel, &v.Status, &at,
			&v.Tasks, &v.Done, &v.Points, &v.DonePoints, &v.Unestimated); err != nil {
			return nil, err
		}
		v.StartDate, v.ReleaseDate, v.ReleasedAt = start.String, rel.String, at.String
		v.Open = v.Tasks - v.Done
		v.Overdue = v.Status == "unreleased" && v.ReleaseDate != "" && v.ReleaseDate < today
		out = append(out, &v)
	}
	return out, rows.Err()
}

// Versions — версии проекта; released — и выпущенные.
func (s *Store) Versions(ctx context.Context, project string, released bool) ([]*Version, error) {
	if err := s.CheckProject(ctx, project); err != nil {
		return nil, err
	}
	where := `v.project = ?`
	if !released {
		where += ` AND v.status = 'unreleased'`
	}
	return s.scanVersions(ctx, s.DB, where, project)
}

// AllVersions — версии всех проектов (для фильтров), без архивных проектов.
func (s *Store) AllVersions(ctx context.Context, released bool) ([]*Version, error) {
	where := `v.project IN (SELECT key FROM projects WHERE archived_at IS NULL)`
	if !released {
		where += ` AND v.status = 'unreleased'`
	}
	vis, vargs := VisSQL(ctx, "v.project")
	if vis != "" {
		where += ` AND ` + vis
	}
	return s.scanVersions(ctx, s.DB, where, vargs...)
}

func versionTx(ctx context.Context, s *Store, q Querier, id int64) (*Version, error) {
	vs, err := s.scanVersions(ctx, q, `v.id = ?`, id)
	if err != nil {
		return nil, err
	}
	if len(vs) == 0 {
		return nil, i18n.NotFound("err.nf.version_id", id)
	}
	return vs[0], nil
}

func (s *Store) Version(ctx context.Context, id int64) (*Version, error) {
	v, err := versionTx(ctx, s, s.DB, id)
	if err == nil && !canSee(ctx, v.Project) {
		return nil, i18n.NotFound("err.nf.version_id", id)
	}
	return v, err
}

func nullStr(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func StringList(ctx context.Context, q Querier, query string, args ...any) ([]string, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// OpenVersions — невыпущенные версии проекта, кроме except, в порядке выпуска.
func (s *Store) OpenVersions(ctx context.Context, project string, except int64) ([]*Version, error) {
	return s.scanVersions(ctx, s.DB, `v.project = ? AND v.status = 'unreleased' AND v.id <> ?`, project, except)
}

// VersionTasks — задачи версии по рангу, вместе с закрытыми.
func (s *Store) VersionTasks(ctx context.Context, id int64) ([]*Task, error) {
	return s.List(ctx, Filter{FixVersion: strconv.FormatInt(id, 10), IncludeArchived: true, ArchivedProject: true, Sort: "rank"})
}
