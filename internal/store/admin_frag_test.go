package store

import (
	"reflect"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
)

// Прежняя склейка (46effb6): текст и аргументы переведённых запросов не изменились, в том числе после rebind.
func TestAdminFragsMatchOldConcat(t *testing.T) {
	ph := func(n int) string { return strings.TrimSuffix(strings.Repeat("?,", n), ",") }
	keys := []string{"a", "b", "c"}

	oldArchived := `st.workflow_id = ? AND st.project_archived AND st.status_key IN (` + ph(len(keys)) + `)`
	oldDelete := `DELETE FROM workflow_statuses WHERE workflow_id = ? AND key NOT IN (` + ph(len(keys)) + `)`
	oldMovable := func(where string) string {
		return `SELECT t.id, t.done_at FROM tasks t JOIN task_state st ON st.task_id = t.id
		WHERE st.status_key = ? AND NOT st.project_archived AND ` + where
	}

	check := func(name, want string, wantArgs []any, got interface {
		SQL() string
		Args() []any
	}) {
		t.Helper()
		if got.SQL() != want || rebind(got.SQL()) != rebind(want) {
			t.Errorf("%s: %q, ждали %q", name, got.SQL(), want)
		}
		if !reflect.DeepEqual(got.Args(), wantArgs) {
			t.Errorf("%s: args %v, ждали %v", name, got.Args(), wantArgs)
		}
	}
	check("ArchivedIn", oldArchived, []any{int64(7), "a", "b", "c"}, archivedInWhere(7, keys))
	check("writeStatuses", oldDelete, []any{int64(7), "a", "b", "c"}, deleteStatusesQuery(7, keys))
	check("MovableTasks/workflow", oldMovable(`st.workflow_id = ?`), []any{"open", int64(7)}, movableQuery("open", issue.MoveScope{Workflow: 7}))
	check("MovableTasks/project", oldMovable(`t.project = ?`), []any{"open", "TSK"}, movableQuery("open", issue.MoveScope{Workflow: 7, Project: "TSK"}))
}
