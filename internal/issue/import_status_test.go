package issue

import (
	"testing"

	"github.com/menkar-dev/doska/internal/workflow"
)

func TestImportFindsTheBacklogUnderAnotherName(t *testing.T) {
	w := &workflow.Workflow{Statuses: []workflow.WStatus{
		{Key: "to_do", Label: "To Do", Category: "backlog"},
		{Key: "done", Label: "Done", Category: "done"},
	}}
	for value, want := range map[string]string{"Backlog": "to_do", "to do": "to_do", "Triage": ""} {
		if got := SuggestImportStatus(w, value, false); got != want {
			t.Errorf("%q: got %q, want %q", value, got, want)
		}
	}
	if got := SuggestImportStatus(w, "Backlog", true); got != "done" {
		t.Errorf("resolved: got %q", got)
	}
}
