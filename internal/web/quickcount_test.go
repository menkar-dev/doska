package web

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// без отбора колонки уже полные: второго запроса нет
func TestCountColumnsOnlyWhenNarrowed(t *testing.T) {
	limit := 2
	for _, x := range []struct {
		f     store.Filter
		calls int
	}{
		{store.Filter{Project: "p", Sprint: "active", Sort: "priority", Category: []string{"active"}}, 0},
		{store.Filter{Project: "p", Also: []string{"type = bug"}}, 1},
		{store.Filter{Project: "p", JQL: "type = bug"}, 1},
		{store.Filter{Project: "p", Assignee: "mine"}, 1},
	} {
		calls := 0
		list := func(_ context.Context, f store.Filter) ([]*store.Task, error) {
			calls++
			f.CountByStatus["in_progress"] = 5
			return nil, nil
		}
		col := &column{Key: "in_progress", WIP: &limit}
		if err := countColumns(context.Background(), list, []*column{col}, x.f); err != nil {
			t.Fatal(err)
		}
		if calls != x.calls || col.Total != 5*x.calls {
			t.Errorf("%+v: запросов %d, всего %d", x.f, calls, col.Total)
		}
	}
}
