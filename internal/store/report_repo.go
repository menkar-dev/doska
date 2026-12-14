package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/menkar-dev/doska/internal/issue"
)

// reportRepo — агрегирующие чтения отчётов и экранов: запросы соединяют таблицы нескольких доменов, правил нет.
// Срезы потока пишет Store.snapFlow (reports.go).
type reportRepo struct{ q Querier }

var _ issue.ReportRepo = reportRepo{}

// ReportRepo — чтения отчётов для сервисного слоя.
func (s *Store) ReportRepo() issue.ReportRepo { return reportRepo{q: s.DB} }

func (r reportRepo) OpenCounts(ctx context.Context) (map[string]int, int, error) {
	vis, vargs := VisSQL(ctx, "t.project")
	if vis != "" {
		vis = " AND " + vis
	}
	// #nosec G202 -- константа FlowCatSQL и VisSQL (плейсхолдеры)
	rows, err := r.q.QueryContext(ctx, `SELECT `+FlowCatSQL+`, COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id
		WHERE st.category IN ('backlog', 'active', 'waiting') AND NOT st.project_archived`+vis+` GROUP BY 1`, vargs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	byKind := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, 0, err
		}
		byKind[k] = n
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	var blocked int
	if err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id
		WHERE st.category IN ('backlog', 'active', 'waiting') AND NOT st.project_archived AND `+OpenBlockerSQL+vis, vargs...).Scan(&blocked); err != nil {
		return nil, 0, err
	}
	return byKind, blocked, nil
}

func (r reportRepo) WaitsOwnerTasks(ctx context.Context) (map[int64]bool, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT t.id FROM tasks t JOIN task_state st ON st.task_id = t.id
		JOIN workflow_statuses ws ON ws.workflow_id = st.workflow_id AND ws.key = t.status WHERE ws.waits_owner`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func (r reportRepo) FlowSeedDay(ctx context.Context, before string) (string, bool, error) {
	var day sql.NullString
	if err := r.q.QueryRowContext(ctx, `SELECT MAX(day) FROM flow_daily WHERE day < ?`, before).Scan(&day); err != nil {
		return "", false, err
	}
	return day.String, day.Valid, nil
}

func (r reportRepo) FlowDays(ctx context.Context, since string) (map[string]bool, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT day, MAX(CAST(approx AS integer)) FROM flow_daily WHERE day >= ? GROUP BY day`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var day string
		var a int
		if err := rows.Scan(&day, &a); err != nil {
			return nil, err
		}
		out[day] = a > 0
	}
	return out, rows.Err()
}

func (r reportRepo) FlowSums(ctx context.Context, since, project string, points bool) (map[string]map[string]int, error) {
	col := "tasks"
	if points {
		col = "points"
	}
	proj, pargs := "f.project NOT IN (SELECT key FROM projects WHERE archived_at IS NOT NULL)", []any{}
	if project != "" {
		proj, pargs = "f.project = ?", []any{project}
	} else if vis, va := VisSQL(ctx, "f.project"); vis != "" {
		proj, pargs = proj+" AND "+vis, va
	}
	// #nosec G202 -- col — одна из констант tasks/points, proj — константа или плейсхолдеры
	rows, err := r.q.QueryContext(ctx, `SELECT f.day, f.category, SUM(f.`+col+`) FROM flow_daily f
		WHERE f.day >= ? AND `+proj+` GROUP BY f.day, f.category`, append([]any{since}, pargs...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]int{}
	for rows.Next() {
		var day, cat string
		var v int
		if err := rows.Scan(&day, &cat, &v); err != nil {
			return nil, err
		}
		if out[day] == nil {
			out[day] = map[string]int{}
		}
		out[day][cat] += v
	}
	return out, rows.Err()
}

func (r reportRepo) VersionCategories(ctx context.Context, version int64) ([]issue.CatTotals, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT `+FlowCatSQL+`, COUNT(*), COALESCE(SUM(t.points), 0) FROM tasks t
		JOIN task_state st ON st.task_id = t.id WHERE t.fix_version = ? GROUP BY 1`, version)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.CatTotals
	for rows.Next() {
		var c issue.CatTotals
		if err := rows.Scan(&c.Category, &c.Tasks, &c.Points); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r reportRepo) EpicTotals(ctx context.Context, ids []int64) ([]issue.EpicTotals, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	// #nosec G202 -- число плейсхолдеров и VisLit (только слаги); значения — аргументами
	q := `SELECT l.src, MIN(c.start_date), MAX(c.due),
		COUNT(CASE WHEN cs.category <> 'cancelled' THEN 1 END), COUNT(CASE WHEN cs.category = 'done' THEN 1 END),
		COALESCE(SUM(CASE WHEN cs.category <> 'cancelled' THEN c.points END), 0),
		COALESCE(SUM(CASE WHEN cs.category = 'done' THEN c.points END), 0)
		FROM task_links l JOIN tasks c ON c.id = l.dst JOIN task_state cs ON cs.task_id = c.id
		WHERE l.kind = 'parent' AND l.src IN (` + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + `)` + AndVis(ctx, "c.project") + ` GROUP BY l.src`
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := r.q.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.EpicTotals
	for rows.Next() {
		var e issue.EpicTotals
		if err := rows.Scan(&e.Epic, &e.MinStart, &e.MaxDue, &e.Children, &e.Done, &e.Points, &e.DonePoints); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (r reportRepo) ProcessStatuses(ctx context.Context, project string) ([]issue.StatusDef, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT ws.key, ws.label, ws.color, ws.category, ws.queue, ws.waits_owner
		FROM workflow_statuses ws JOIN workflows w ON w.id = ws.workflow_id
		WHERE ws.workflow_id IN (SELECT workflow_id FROM projects WHERE (?1 = '' AND archived_at IS NULL) OR key = ?1)
		ORDER BY w.id, ws.pos`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.StatusDef
	for rows.Next() {
		var d issue.StatusDef
		if err := rows.Scan(&d.Key, &d.Label, &d.Color, &d.Category, &d.Queue, &d.WaitsOwner); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (r reportRepo) StatusWaitsOwner(ctx context.Context, status, project string) (bool, error) {
	var waits bool
	err := r.q.QueryRowContext(ctx, `SELECT ws.waits_owner FROM workflow_statuses ws
		WHERE ws.key = ? AND ws.workflow_id = COALESCE((SELECT workflow_id FROM projects WHERE key = ?), (SELECT id FROM workflows WHERE is_default))`,
		status, project).Scan(&waits)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	return waits, nil
}

func (r reportRepo) StatusLabels(ctx context.Context) ([]issue.StatusLabel, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT key, label FROM workflow_statuses`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []issue.StatusLabel
	for rows.Next() {
		var l issue.StatusLabel
		if err := rows.Scan(&l.Key, &l.Label); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// StatusChangedAt узнаёт смену статуса по формам события: прежние записи — «Статус: A → B», «Спринт: …, Статус: A → B»
// и «Статус «A» → «B»…» (правка процесса, миграции); новые — ev.chg с полем State (в том числе внутри ev.join)
// и ev.status_remap / ev.status_cat.
func (r reportRepo) StatusChangedAt(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	ph := make([]string, len(ids))
	for i, id := range ids {
		args[i], ph[i] = id, "?"
	}
	// #nosec G202 -- плейсхолдеры по числу id: значения идут аргументами
	rows, err := r.q.QueryContext(ctx, `SELECT task_id, MAX(at) FROM entries WHERE kind = 'event' AND (text LIKE 'Статус: %' OR text LIKE 'Спринт: %, Статус: %' OR text LIKE 'Статус «%'
		OR key IN ('ev.status_remap', 'ev.status_cat') OR (key IN ('ev.chg', 'ev.join') AND args LIKE '%"v":"State"%'))
		AND task_id IN (`+strings.Join(ph, ",")+`) GROUP BY task_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var at string
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}

// snapFlow — сегодняшний срез по проектам и категориям; вызывается в Write().
func (s *Store) snapFlow(ctx context.Context, tx *sql.Tx) error {
	day := s.Today()
	if _, err := tx.ExecContext(ctx, `DELETE FROM flow_daily WHERE day = ?`, day); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO flow_daily(project, day, category, tasks, points, approx) `+flowSnapSelect, day)
	return err
}
