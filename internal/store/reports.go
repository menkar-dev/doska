package store

import (
	"context"
	"database/sql"
	"html/template"
	"math"
	"sort"
	"time"

	"github.com/menkar-dev/doska/internal/workflow"
)

// VelocityAvg — среднее «сделано» n последних закрытых спринтов проекта (0 — закрытых нет).
func (s *Store) VelocityAvg(ctx context.Context, q Querier, n int) (float64, error) {
	all, err := s.scanSprints(ctx, q, "s.state = 'closed'")
	if err != nil {
		return 0, err
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].CompletedAt != all[j].CompletedAt {
			return all[i].CompletedAt > all[j].CompletedAt
		}
		return all[i].ID > all[j].ID
	})
	if len(all) > n {
		all = all[:n]
	}
	if len(all) == 0 {
		return 0, nil
	}
	sum := 0
	for _, sp := range all {
		sum += sp.DonePoints
	}
	return math.Round(float64(sum)/float64(len(all))*10) / 10, nil
}

func Esc(v string) string { return template.HTMLEscapeString(v) }

// FlowCatSQL — категория задачи для срезов: очередь отдельно от работы.
const FlowCatSQL = `CASE WHEN st.category = 'active' AND st.queue THEN 'queue' ELSE st.category END`

// flowSnapSelect — срез по проектам и категориям на день (параметр — день).
const flowSnapSelect = `SELECT COALESCE(t.project, ''), ?, ` + FlowCatSQL + `, COUNT(*), COALESCE(SUM(t.points), 0), false
	FROM tasks t JOIN task_state st ON st.task_id = t.id GROUP BY COALESCE(t.project, ''), ` + FlowCatSQL

// snapFlow — сегодняшний срез по проектам и категориям; вызывается в Write().
func (s *Store) snapFlow(ctx context.Context, tx *sql.Tx) error {
	day := s.Today()
	if _, err := tx.ExecContext(ctx, `DELETE FROM flow_daily WHERE day = ?`, day); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO flow_daily(project, day, category, tasks, points, approx) `+flowSnapSelect, day)
	return err
}

// backfillFlow — срезы за прошлые дни для миграции: по датам создания и закрытия.
// Помечается approx: точной истории категорий до этого дня нет.
func backfillFlow(ctx context.Context, tx *sql.Tx) error {
	type tk struct {
		project, cat  string
		created, done string
		points        int
	}
	rows, err := tx.QueryContext(ctx, `SELECT COALESCE(t.project, ''), st.category, t.created_at, t.done_at, COALESCE(t.points, 0)
		FROM tasks t JOIN task_state st ON st.task_id = t.id`)
	if err != nil {
		return err
	}
	var ts []tk
	first := ""
	localDay := func(stamp string) string {
		at, err := time.Parse(TimeLayout, stamp)
		if err != nil {
			if len(stamp) >= 10 {
				return stamp[:10]
			}
			return ""
		}
		return at.Local().Format(DateLayout)
	}
	for rows.Next() {
		var x tk
		var done sql.NullString // NULL — не закрыта (в Postgres done_at бывает только NULL)
		if err := rows.Scan(&x.project, &x.cat, &x.created, &done, &x.points); err != nil {
			rows.Close()
			return err
		}
		x.done = done.String
		x.created = localDay(x.created)
		if x.done != "" {
			x.done = localDay(x.done)
		}
		if x.created != "" && (first == "" || x.created < first) {
			first = x.created
		}
		ts = append(ts, x)
	}
	rows.Close()
	today := time.Now()
	// Сегодня — точный срез: нынешнее состояние известно.
	if _, err := tx.ExecContext(ctx, `INSERT INTO flow_daily(project, day, category, tasks, points, approx)
		SELECT COALESCE(t.project, ''), ?, st.category, COUNT(*), COALESCE(SUM(t.points), 0), false
		FROM tasks t JOIN task_state st ON st.task_id = t.id GROUP BY COALESCE(t.project, ''), st.category`, today.Format(DateLayout)); err != nil {
		return err
	}
	if first == "" {
		return nil
	}
	start, _ := time.ParseInLocation(DateLayout, first, time.Local)
	if lim := today.AddDate(0, 0, -365); start.Before(lim) {
		start = lim
	}
	for d := start; d.Format(DateLayout) < today.Format(DateLayout); d = d.AddDate(0, 0, 1) {
		day := d.Format(DateLayout)
		type key struct{ p, c string }
		agg := map[key][2]int{}
		for _, x := range ts {
			if x.created == "" || x.created > day {
				continue
			}
			c := x.cat
			switch {
			case x.done != "" && x.done <= day:
				if !workflow.IsClosed(c) {
					c = "done"
				}
			case workflow.IsClosed(c):
				c = "active"
			}
			v := agg[key{x.project, c}]
			agg[key{x.project, c}] = [2]int{v[0] + 1, v[1] + x.points}
		}
		for k, v := range agg {
			if _, err := tx.ExecContext(ctx, `INSERT INTO flow_daily(project, day, category, tasks, points, approx) VALUES (?,?,?,?,?,true) ON CONFLICT DO NOTHING`,
				k.p, day, k.c, v[0], v[1]); err != nil {
				return err
			}
		}
	}
	return nil
}
