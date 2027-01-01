package workflow

import (
	"slices"
	"testing"
)

func TestEntryStatuses(t *testing.T) {
	w := &Workflow{Statuses: []WStatus{
		{Key: "idea", Category: "backlog"}, {Key: "todo", Category: "active", Queue: true}, {Key: "doing", Category: "active"},
		{Key: "asked", Category: "waiting"}, {Key: "later", Category: "backlog"}, {Key: "done", Category: "done"},
	}, Transitions: []Transition{{From: "idea", To: "todo"}, {From: "idea", To: "asked"}, {From: "idea", To: "done"}, {From: "todo", To: "doing"}, {From: "todo", To: "idea"}}}
	keys := func(in bool) (out []string) {
		for _, s := range w.EntryStatuses(in) {
			out = append(out, s.Key)
		}
		return
	}
	if got := keys(false); !slices.Equal(got, []string{"idea", "todo", "asked", "later"}) {
		t.Errorf("в бэклог: %v", got)
	}
	if got := keys(true); !slices.Equal(got, []string{"todo", "doing"}) {
		t.Errorf("в спринт: %v", got)
	}
	w.Statuses[1].Queue = false // without a queue a sprint does not change the status
	if got := keys(true); !slices.Equal(got, []string{"idea", "todo", "asked", "later"}) {
		t.Errorf("в спринт без очереди: %v", got)
	}
	if got := (&Workflow{}).EntryStatuses(false); got != nil {
		t.Errorf("пустой процесс: %v", got)
	}
}
