package workflow

import "testing"

func TestInitialStatusOfPrivateColumns(t *testing.T) {
	w := &Workflow{Statuses: []WStatus{{Key: "done", Category: "done"}, {Key: "doing", Category: "active"}, {Key: "todo", Category: "backlog"}}}
	if got := w.InitialStatus().Key; got != "todo" {
		t.Fatalf("shared workflow: %s", got)
	}
	w.Project = "fair"
	if got := w.InitialStatus().Key; got != "doing" {
		t.Fatalf("private columns start at the first open one: %s", got)
	}
}
