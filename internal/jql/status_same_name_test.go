package jql

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// "To Do" is the key ready in one process and the key todo in another, where todo of the first is Backlog.
func TestStatusNameIsReadInItsOwnProcess(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	ids := map[string]int64{}
	mk := func(name, project string, sts ...workflow.WStatus) {
		in := store.WorkflowInput{Name: name, Statuses: sts, Author: "test"}
		for i := 1; i < len(sts); i++ {
			in.Transitions = append(in.Transitions, workflow.Transition{From: sts[i-1].Key, To: sts[i].Key})
		}
		wf, err := s.CreateWorkflow(ctx, in)
		store.Must(t, err)
		store.Must(t, store.ErrOnly(s.CreateProject(ctx, store.ProjectInput{Key: project, WorkflowID: wf.ID, Author: "test"})))
		for i, st := range sts {
			id := store.Mk(t, s, project+" "+st.Key, func(n *store.NewTask) { n.Project = project })
			for _, step := range sts[1 : i+1] {
				store.Must(t, store.ErrOnly(s.Update(ctx, id, store.Patch{Status: store.Ptr(step.Key), Author: "test", AckWarnings: true})))
			}
			ids[project+" "+st.Key] = id
		}
	}
	mk("Whole", "whole", workflow.WStatus{Key: "todo", Label: "Backlog", Category: "backlog"},
		workflow.WStatus{Key: "ready", Label: "To Do", Category: "active"}, workflow.WStatus{Key: "done", Label: "Done", Category: "done"})
	mk("Short", "short", workflow.WStatus{Key: "todo", Label: "To do", Category: "backlog"},
		workflow.WStatus{Key: "done", Label: "Done", Category: "done"})

	find := func(jql string, f *issue.SavedFilter) []string {
		t.Helper()
		res, err := s.Search(ctx, store.SearchInput{JQL: jql, Filter: f, Limit: 100})
		store.Must(t, err)
		var out []string
		for name, id := range ids {
			if slices.ContainsFunc(res.Tasks, func(x *store.Task) bool { return x.ID == id }) {
				out = append(out, name)
			}
		}
		slices.Sort(out)
		return out
	}
	const mine = `project in (whole, short) AND `
	for jql, want := range map[string]string{
		`status = "To Do"`:          "short todo, whole ready",
		`status = Backlog`:          "whole todo",
		`status = todo`:             "short todo, whole todo",
		`status = ready`:            "whole ready",
		`status != "To Do"`:         "short done, whole done, whole todo",
		`status in (Backlog, done)`: "short done, whole done, whole todo",
		`status not in ("to do")`:   "short done, whole done, whole todo",
	} {
		if got := strings.Join(find(mine+jql, nil), ", "); got != want {
			t.Errorf("%s: %s; want %s", jql, got, want)
		}
		stored, err := s.FilterRepo().StoreJQL(ctx, mine+jql)
		store.Must(t, err)
		again, err := s.FilterRepo().StoreJQL(ctx, stored)
		if err != nil || again != stored {
			t.Errorf("%s: saved again %q, %v; want %q", jql, again, err, stored)
		}
		shown := s.FilterRepo().ShowJQL(ctx, stored)
		if got := strings.Join(find(shown, nil), ", "); strings.Contains(shown, "#") || got != want {
			t.Errorf("%s: shown as %s finds %s; want %s", jql, shown, got, want)
		}
		_, err = s.CreateFilter(ctx, store.FilterInput{Name: store.Ptr(jql), JQL: store.Ptr(mine + jql), Author: "test"})
		store.Must(t, err)
		f, err := s.FilterByRef(ctx, jql)
		store.Must(t, err)
		if got := strings.Join(find("", f), ", "); got != want {
			t.Errorf("%s: the saved filter finds %s; want %s", jql, got, want)
		}
	}

	// a saved filter follows a new name of the column
	f, err := s.FilterByRef(ctx, `status = "To Do"`)
	store.Must(t, err)
	store.MustExec(t, s.DB, `UPDATE workflow_statuses SET label = 'Queue' WHERE key = 'ready' AND workflow_id = (SELECT id FROM workflows WHERE name = 'Whole')`)
	if got := strings.Join(find("", f), ", "); got != "short todo, whole ready" {
		t.Errorf("after a rename: %s", got)
	}
}
