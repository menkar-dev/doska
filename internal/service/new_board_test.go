package service

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

func TestDemoOnNewBoard(t *testing.T) {
	s := store.OpenNewBoard(t)
	files, err := store.NewFiles(t.TempDir(), 1<<20, 0)
	store.Must(t, err)
	s.Files = files
	svc, ctx := New(s), context.Background()
	store.Must(t, svc.Demo().AutoInstall(ctx, true))
	d, err := svc.Demo().State(ctx)
	store.Must(t, err)
	if !d.Installed {
		t.Fatalf("%+v", d)
	}
	demoReports(t, s, svc, d.Project)
	if n := count(t, s, `SELECT COUNT(*) FROM task_state WHERE status_key = 'to_do'`); n == 0 {
		t.Error("nothing is in To Do")
	}
	if n := count(t, s, `SELECT COUNT(*) FROM workflow_statuses WHERE key IN ('todo', 'ready')`); n != 0 {
		t.Errorf("statuses of the previous process: %d", n)
	}
	store.Must(t, svc.Demo().Remove(ctx, 0))
	if n := count(t, s, `SELECT COUNT(*) FROM workflows`); n != 1 {
		t.Errorf("processes after the removal: %d", n)
	}
}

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
		list, err := s.List(ctx, store.Filter{Project: "plain", Status: []string{status}, Backlog: true})
		store.Must(t, err)
		if len(list) != n {
			t.Errorf("%s holds %d, want %d", status, len(list), n)
		}
	}
}
