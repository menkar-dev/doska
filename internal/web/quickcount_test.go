package web

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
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
			f.CountByProject["in_progress"] = map[string]int{"p": 5}
			return nil, nil
		}
		col := &column{Key: "in_progress", WIP: &limit}
		if err := countColumns(context.Background(), list, []*column{col}, x.f, nil); err != nil {
			t.Fatal(err)
		}
		if calls != x.calls || col.Total != 5*x.calls {
			t.Errorf("%+v: запросов %d, всего %d", x.f, calls, col.Total)
		}
	}
}

// A column that holds only what waits in a sprint is counted so too, whatever the board has read.
func TestCountColumnsOfAQueueOfSprints(t *testing.T) {
	limit := 2
	queued := map[string]bool{}
	list := func(_ context.Context, f store.Filter) ([]*store.Task, error) {
		for _, key := range f.Status {
			queued[key] = f.Queued
		}
		return nil, nil
	}
	cols := []*column{{Key: "to_do", WIP: &limit, sprintOnly: true}, {Key: "doing", WIP: &limit}}
	if err := countColumns(context.Background(), list, cols, store.Filter{Project: "p", JQL: "type = bug"}, nil); err != nil {
		t.Fatal(err)
	}
	if len(queued) != 2 || !queued["to_do"] || queued["doing"] {
		t.Errorf("counted by what waits in a sprint: %v", queued)
	}
}

// Two projects with a limit of 2 hold four cards together; the one with three is over its own.
func TestLimitsOfAllProjectsAddUp(t *testing.T) {
	two := 2
	projects := []*service.ProjectDTO{{Key: "a", Name: "Alpha"}, {Key: "b", Name: "Beta"}, {Key: "old", Name: "Old", Archived: true}}
	board := func(cards ...string) *column {
		c := &column{Key: "qa", limits: map[string]*int{"a": &two, "b": &two, "old": &two}}
		for _, p := range cards {
			c.Cards = append(c.Cards, card{Task: &store.Task{Project: p}})
		}
		return c
	}
	count := func(c *column, f store.Filter, all map[string]int) {
		t.Helper()
		c.limit(projects)
		err := countColumns(t.Context(), func(_ context.Context, f store.Filter) ([]*store.Task, error) {
			f.CountByProject["qa"] = all
			return nil, nil
		}, []*column{c}, f, projects)
		if err != nil {
			t.Fatal(err)
		}
	}
	c := board("a", "a", "b", "b")
	if count(c, store.Filter{}, nil); c.WIPText() != "4 / 4" || len(c.Over) != 0 {
		t.Errorf("full: %s, over %v", c.WIPText(), c.Over)
	}
	c = board("a", "a", "a")
	if count(c, store.Filter{}, nil); c.WIPText() != "3 / 4" || len(c.Over) != 1 || c.Over[0] != (overLimit{"Alpha", 3, 2}) {
		t.Errorf("one is over: %s, over %v", c.WIPText(), c.Over)
	}
	c = board("a")
	if count(c, store.Filter{JQL: "type = bug"}, map[string]int{"a": 3, "b": 1}); !c.Filtered() || c.Total != 4 || len(c.Over) != 1 {
		t.Errorf("a filter hides who is over: total %d, over %v", c.Total, c.Over)
	}
	c = board("a", "a", "a")
	c.limits["b"] = nil
	if count(c, store.Filter{}, nil); c.WIPText() != "3" || len(c.Over) != 1 {
		t.Errorf("a project without a limit: %s, over %v", c.WIPText(), c.Over)
	}
}
