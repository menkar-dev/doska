package jql

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

func TestPgMeasureCustom(t *testing.T) {
	s, _ := customStore(t)
	ctx := context.Background()
	var rep strings.Builder
	have := 0
	for _, n := range []int{10000, 50000} {
		_, err := s.DB.ExecContext(ctx, `WITH d AS (SELECT key, config -> 'options' o FROM fields)
			INSERT INTO tasks(id, title, project, status_id, rank, created_at, updated_at, search, custom)
			SELECT 1000 + i, 't' || i, 'infra', (SELECT s.id FROM workflow_statuses s JOIN workflows w ON w.id = s.workflow_id
				WHERE w.is_default AND s.category = 'backlog' ORDER BY s.pos LIMIT 1), 'zz' || i || 'z', '2026-12-01T00:00:00Z', '2026-12-02T00:00:00Z', 't',
			jsonb_strip_nulls(jsonb_build_object(
				'cf_stage', (SELECT o -> (CASE WHEN i % 50 = 0 THEN 0 WHEN i % 2 = 0 THEN 1 ELSE 2 END) ->> 'id' FROM d WHERE key = 'cf_stage'),
				'cf_cost', CASE WHEN i % 5 > 0 THEN i % 1000 END,
				'cf_ship_on', CASE WHEN i % 4 > 0 THEN to_char(date '2026-01-01' + i % 365, 'YYYY-MM-DD') END,
				'cf_note', CASE WHEN i % 3 > 0 THEN 'note number ' || i END,
				'cf_checker', CASE WHEN i % 100 = 0 THEN 'owner' END,
				'cf_where', CASE WHEN i % 20 = 0 THEN (SELECT jsonb_build_array(o -> 0 ->> 'id') FROM d WHERE key = 'cf_where') END))
			FROM generate_series(?::int, ?::int) i`, have+1, n)
		store.Must(t, err)
		have = n
		store.MustExec(t, s.DB, `ANALYZE tasks`)
		fmt.Fprintf(&rep, "\n=== %d issues\n", n)
		for _, q := range []string{`cf_stage = Zeta`, `cf_stage = Alpha`, `cf_stage in (Zeta, "Mid one")`, `cf_where = Zeta`, `cf_checker = me`, `cf_cost = 7`,
			`cf_cost > 990`, `"Ship on" >= 2026-12-20`, `Note ~ "number 123"`, `cf_note is empty`, `ORDER BY cf_cost DESC`, `ORDER BY cf_ship_on`, `ORDER BY cf_stage`,
			`cf_stage = Zeta ORDER BY cf_cost`, `project = infra ORDER BY priority`} {
			jq, err := store.CompileJQL(ctx, s.DB, q, time.Now())
			store.Must(t, err)
			sql := `SELECT t.id FROM tasks t`
			if jq.Where != "" {
				sql += " WHERE " + jq.Where
			}
			sql += jq.Order + " LIMIT 500"
			if q == "cf_stage = Zeta" {
				sql = `SELECT t.id FROM tasks t WHERE ` + jq.Where + ` ORDER BY t.priority, t.updated_at DESC, t.id`
			}
			var plan []string
			rows, err := s.DB.QueryContext(ctx, `EXPLAIN (ANALYZE, COSTS OFF, TIMING ON) `+sql, jq.Args...)
			store.Must(t, err)
			for rows.Next() {
				var l string
				store.Must(t, rows.Scan(&l))
				if strings.Contains(l, "Scan") || strings.Contains(l, "Execution") {
					plan = append(plan, strings.TrimSpace(l))
				}
			}
			rows.Close()
			best := time.Hour
			for range 3 {
				at := time.Now()
				_, err := s.Search(ctx, store.SearchInput{JQL: q})
				store.Must(t, err)
				best = min(best, time.Since(at))
			}
			fmt.Fprintf(&rep, "%s | search %v | %s\n", q, best.Round(time.Millisecond), strings.Join(plan, " ; "))
		}
	}
	t.Error(rep.String())
}
