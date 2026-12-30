package store

import "github.com/menkar-dev/doska/internal/workflow"

// The columns a new simple project starts with; moving between them is free and they have no limits.
func simpleColumns() []workflow.WStatus {
	return []workflow.WStatus{
		{Key: "todo", Label: "To do", Color: "#868e96", Category: "backlog"},
		{Key: "in_progress", Label: "In progress", Color: "#3b5bdb", Category: "active"},
		{Key: "waiting_owner", Label: "Waiting for a decision", Color: "#b54708", Category: "waiting", WaitsOwner: true},
		{Key: "done", Label: "Done", Color: "#2b8a3e", Category: "done"},
		{Key: "cancelled", Label: "Won't do", Color: "#adb5bd", Category: "cancelled"},
	}
}
