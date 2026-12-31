package store

import "github.com/menkar-dev/doska/internal/workflow"

// The columns a new simple project starts with; moving between them is free and they have no limits.
// The first one takes the key full has for it, so that a switch between the modes moves no issues.
func simpleColumns(full *workflow.Workflow) []workflow.WStatus {
	first := "todo"
	if s := full.Status("to_do"); s != nil && s.Category == "backlog" {
		first = s.Key
	}
	return []workflow.WStatus{
		{Key: first, Label: "To do", Color: "#868e96", Category: "backlog"},
		{Key: "in_progress", Label: "In progress", Color: "#3b5bdb", Category: "active"},
		{Key: "waiting_owner", Label: "Waiting for a decision", Color: "#b54708", Category: "waiting", WaitsOwner: true},
		{Key: "done", Label: "Done", Color: "#2b8a3e", Category: "done"},
		{Key: "cancelled", Label: "Won't do", Color: "#adb5bd", Category: "cancelled"},
	}
}
