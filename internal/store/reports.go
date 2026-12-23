package store

import (
	"context"
	"html/template"
	"math"
	"slices"
	"sort"

	"github.com/menkar-dev/doska/internal/issue"
)

// VelocityAvg — среднее «сделано» n последних закрытых спринтов проекта (0 — закрытых нет).
func (s *Store) VelocityAvg(ctx context.Context, q Querier, n int) (float64, error) {
	all, err := sprintRepo{q: q}.ClosedSprints(ctx)
	if err != nil {
		return 0, err
	}
	all = slices.DeleteFunc(all, func(sp *issue.Sprint) bool { return sp.Demo })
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
