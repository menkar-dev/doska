package issue

import (
	"testing"

	"github.com/menkar-dev/doska/internal/workflow"
)

func TestColumnKey(t *testing.T) {
	w := &workflow.Workflow{Statuses: []workflow.WStatus{{Key: "todo"}, {Key: "column"}}}
	full := &workflow.Workflow{Statuses: []workflow.WStatus{{Key: "done", Category: "done"}, {Key: "review", Category: "active"}}}
	for label, want := range map[string]string{
		"Ask the school": "ask_the_school", "To do!": "to_do", "Todo": "todo_2", "Склад": "column_2",
		"2024 plans": "c_2024_plans", "Review": "review", "Done": "done_2", // done is a closed status in the full workflow
	} {
		if got := columnKey(label, "active", w, full); got != want {
			t.Errorf("%q: %q, want %q", label, got, want)
		}
	}
}

func TestSimpleColumns(t *testing.T) {
	five := 5
	full := []workflow.WStatus{
		{ID: 1, Key: "todo", Category: "backlog", WIP: &five},
		{ID: 2, Key: "review", Category: "active"},
		{ID: 3, Key: "qa", Category: "active"},
	}
	got := simpleColumns(nil, full, nil, true)
	if len(got) != 3 || got[0].ID != 0 || got[0].WIP != nil {
		t.Fatalf("first switch copies every status without limits: %+v", got)
	}
	kept := []workflow.WStatus{{ID: 7, Key: "todo", Category: "active"}, {ID: 8, Key: "ask", Category: "active"}}
	got = simpleColumns(kept, full, map[string]int{"qa": 1}, false)
	if len(got) != 3 || got[0].ID != 7 || got[0].Category != "backlog" || got[2].Key != "qa" {
		t.Fatalf("kept columns, plus the ones holding cards: %+v", got)
	}
	kept = []workflow.WStatus{{Key: "todo", Category: "backlog"}, {Key: "done", Category: "done"}}
	got = simpleColumns(kept, full, map[string]int{"qa": 1}, false)
	if len(got) != 3 || got[1].Key != "qa" || got[2].Key != "done" {
		t.Fatalf("an added column goes before the closed ones: %+v", got)
	}
}
