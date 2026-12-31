package service

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

func TestImportOnNewBoard(t *testing.T) {
	s := store.OpenNewBoard(t)
	svc, ctx := New(s), WithActor(context.Background(), Actor{Via: ViaUI})
	data := jiraFile(t)
	a, err := svc.Import().Analyze(ctx, data, newTarget("acme"))
	store.Must(t, err)
	for _, v := range a.Statuses {
		if want := map[string]string{"To Do": "to_do", "In Progress": "in_progress", "Shipped": "done"}[v.Value]; want != "" && v.Suggest != want {
			t.Errorf("%s is taken for %q", v.Value, v.Suggest)
		}
	}
	_, r := runImport(t, svc, ctx, data, newTarget("acme"))
	if r.Imported != 5 {
		t.Fatalf("jira: %+v", r)
	}
	if got := taskByKey(t, s, svc, ctx, "ACME-4"); got.status != "to_do" {
		t.Errorf("a To Do of Jira is in %s", got.status)
	}

	plain := ImportOptionsDTO{Target: ImportTargetDTO{New: true, Key: "plain", Name: "Plain"}}
	_, r = runImport(t, svc, ctx, []byte("Title,Status\nOne,To Do\nTwo,Testing\nThree,\n"), plain)
	if r.Imported != 3 {
		t.Fatalf("csv: %+v", r)
	}
	for status, n := range map[string]int{"to_do": 2, "qa": 1} {
		if got := count(t, s, `SELECT COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id
			WHERE t.project = 'plain' AND st.status_key = '`+status+`'`); got != n {
			t.Errorf("%s holds %d, want %d", status, got, n)
		}
	}
}
