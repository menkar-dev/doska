package issue

import (
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/workflow"
)

// "key:category", and ":q" after it for the queue of sprints
func colStatuses(pairs ...string) *workflow.Workflow {
	w := &workflow.Workflow{}
	for _, p := range pairs {
		k, cat, _ := strings.Cut(p, ":")
		cat, queue, _ := strings.Cut(cat, ":")
		w.Statuses = append(w.Statuses, workflow.WStatus{Key: k, Category: cat, Queue: queue == "q"})
	}
	return w
}

var colFlow = colStatuses("bl:backlog", "todo:active:q", "wip:active", "done:done", "no:cancelled")

func drawn(layout []ColumnSlot, backlog, cancelled bool) string {
	var out []string
	for _, s := range layout {
		if s.Drawn(backlog, cancelled) {
			out = append(out, s.Status.Key)
		}
	}
	return strings.Join(out, " ")
}

func TestBoardLayoutWithoutSetting(t *testing.T) {
	l := BoardLayout(colFlow, nil)
	for _, c := range []struct {
		backlog, cancelled bool
		want               string
	}{{false, false, "todo wip done"}, {true, false, "bl todo wip done"}, {false, true, "todo wip done no"}} {
		if got := drawn(l, c.backlog, c.cancelled); got != c.want {
			t.Errorf("%v %v: %q, want %q", c.backlog, c.cancelled, got, c.want)
		}
	}
	if BacklogInColumns(l, false) {
		t.Error("the side panel stays without a setting")
	}
}

func TestBoardLayoutSaved(t *testing.T) {
	saved := []BoardColumn{{"done", true}, {"no", true}, {"gone", true}, {"todo", false}, {"bl", true}}
	l := BoardLayout(colFlow, saved)
	// wip is not listed: it follows todo, its neighbour in the workflow
	if got := drawn(l, false, false); got != "done no wip bl" {
		t.Fatalf("columns: %q", got)
	}
	if !BacklogInColumns(l, false) || BacklogInColumns(l, true) {
		t.Fatal("a backlog column replaces the panel only without a sprint")
	}
	hidden := func(cancelled, panel bool) (out string) {
		for _, s := range l {
			if s.Hidden(false, cancelled, panel) {
				out += s.Status.Key + " "
			}
		}
		return strings.TrimSpace(out)
	}
	if got := hidden(false, false); got != "todo" {
		t.Fatalf("hidden: %q", got)
	}
}

func TestBoardLayoutHidden(t *testing.T) {
	l := BoardLayout(colFlow, []BoardColumn{{"bl", false}, {"todo", true}, {"no", false}})
	if got := drawn(l, true, false); got != "todo wip done" {
		t.Fatalf("columns: %q", got)
	}
	if got := drawn(l, true, true); got != "todo wip done no" {
		t.Fatalf("archived filter: %q", got)
	}
	bl, no := l[0], l[len(l)-1]
	if bl.Hidden(false, false, true) || !bl.Hidden(false, false, false) {
		t.Error("backlog in the side panel is not hidden")
	}
	if !no.Hidden(false, false, false) || no.Hidden(false, true, false) {
		t.Error("cancelled is hidden unless the archived filter shows it")
	}
}

func TestBoardLayoutNewStatusFirst(t *testing.T) {
	l := BoardLayout(colStatuses("new:active", "todo:active", "rev:waiting"), []BoardColumn{{"todo", true}})
	if got := drawn(l, false, false); got != "new todo rev" {
		t.Fatalf("columns: %q", got)
	}
}

func TestBoardLayoutUnlistedBacklog(t *testing.T) {
	s := BoardLayout(colStatuses("bl:backlog", "todo:active:q", "no:cancelled"), []BoardColumn{{"todo", true}})
	bl, no := s[0], s[2]
	if !bl.Hidden(false, false, false) {
		t.Error("undrawn and no panel: counted")
	}
	if bl.Hidden(false, false, true) || bl.Hidden(true, false, false) {
		t.Error("in the panel or drawn: not counted")
	}
	if no.Hidden(false, false, false) {
		t.Error("an unlisted cancelled status follows the default")
	}
}

func TestCheckBoardColumns(t *testing.T) {
	for _, bad := range [][]BoardColumn{{{"zz", true}}, {{"todo", true}, {"todo", false}}, {{"todo", false}}} {
		if CheckBoardColumns(bad, colFlow.Statuses) == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	for _, ok := range [][]BoardColumn{nil, {{"todo", true}, {"bl", false}}} {
		if err := CheckBoardColumns(ok, colFlow.Statuses); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
}

// Without a queue the backlog status is where a sprint starts: it is on the board by default, the list the settings
// send keeps it, and unchecked it is counted, but for what the panel holds.
func TestBoardLayoutQueueOfSprints(t *testing.T) {
	flat := colStatuses("todo:backlog", "wip:active", "done:done")
	l := BoardLayout(flat, nil)
	if todo := l[0]; !todo.Queue || !todo.ByDefault() || !todo.Shown {
		t.Errorf("no queue: %+v", todo)
	}
	if bl := BoardLayout(colFlow, nil)[0]; bl.Queue || bl.ByDefault() || bl.Shown {
		t.Errorf("a queue behind the backlog: %+v", bl)
	}
	var sent []BoardColumn
	for _, s := range l {
		sent = append(sent, BoardColumn{s.Status.Key, s.Shown})
	}
	if got := drawn(BoardLayout(flat, sent), true, false); got != "todo wip done" {
		t.Errorf("the list as the settings send it, on the board of a sprint: %q", got)
	}
	sent[0].Shown = false
	todo := BoardLayout(flat, sent)[0]
	if todo.Drawn(true, false) || !todo.Hidden(true, false, false) {
		t.Errorf("unchecked, on the board of a sprint: %+v", todo)
	}
	// without a sprint the panel holds what stands in no open sprint, and only that
	if todo.Hidden(false, false, true) || !todo.Hidden(false, false, false) {
		t.Errorf("unchecked, without a sprint: %+v", todo)
	}
}
