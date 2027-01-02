package web

import (
	"context"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"

	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

func qaWF(t *testing.T, s *store.Store, project, name, key, label string) {
	t.Helper()
	ctx := context.Background()
	wf, err := s.CreateWorkflow(ctx, store.WorkflowInput{Name: name, Author: "test", Statuses: []workflow.WStatus{
		{Key: "todo", Label: "Backlog", Category: "backlog"},
		{Key: key, Label: label, Category: "active"},
		{Key: "done", Label: "Done", Category: "done"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	prefix, pname := strings.ToUpper(project)+"X", "Proj "+project
	if _, err := s.CreateProject(ctx, store.ProjectInput{Key: project, Prefix: &prefix, Name: &pname, WorkflowID: wf.ID, Author: "test"}); err != nil {
		t.Fatal(err)
	}
}

// The standard workflow (lower id) says "In Progress", pa says "В работе".
func TestSuggestStatusLabelOfQueryProject(t *testing.T) {
	s := store.NewTestStore(t)
	qaWF(t, s, "pa", "QA A", "in_progress", "В работе")
	res := sg(t, s, "project = pa AND status = |")
	if find(res, "В работе") == nil {
		t.Fatalf("нет подписи процесса проекта pa «В работе»: %v", texts(res))
	}
	if find(res, "In Progress") != nil {
		t.Errorf("подпись чужого процесса в запросе про pa: %v", texts(res))
	}
}

// A label is a status of its own workflow only, a key is the status of all.
func TestInsertedLabelFindsItsOwnWorkflow(t *testing.T) {
	s := store.NewTestStore(t)
	qaWF(t, s, "pa", "QA A", "in_progress", "В работе")
	qaWF(t, s, "pb", "QA B", "in_progress", "In Progress")
	store.Mk(t, s, "a", func(n *store.NewTask) { n.Project = "pa" }, store.WithStatus("in_progress"))
	store.Mk(t, s, "b", func(n *store.NewTask) { n.Project = "pb" }, store.WithStatus("in_progress"))
	for q, want := range map[string]int{`status = "В работе"`: 1, `status = in_progress`: 2} {
		res, err := s.Search(context.Background(), store.SearchInput{JQL: q})
		if err != nil {
			t.Fatal(err)
		}
		if res.Total != want {
			t.Errorf("%s: %d, ждали %d", q, res.Total, want)
		}
	}
	if it := find(sg(t, s, "status = |"), "В работе"); it == nil || *it.Count != 1 {
		t.Errorf("подсказка обещает не то, что найдёт поиск: %+v", it)
	}
}

func TestSuggestStatusesByQueryProjects(t *testing.T) {
	s := store.NewTestStore(t)
	qaWF(t, s, "pa", "QA A", "in_progress", "В работе")
	qaWF(t, s, "pb", "QA B", "in_progress", "Doing")
	for _, c := range []struct {
		q         string
		has, lack []string
	}{
		{"project IN (pa, pb) AND status = |", []string{"В работе"}, []string{"In Progress"}},
		{"project != pa AND status = |", []string{"In Progress"}, nil},
		{"NOT project = pa AND status = |", []string{"In Progress"}, nil},
		{"project = PAX AND status = |", []string{"В работе"}, []string{"In Progress", "Doing"}},
		{"project = \"proj pa\" AND status = |", []string{"В работе"}, []string{"In Progress", "Doing"}},
		{"status = | AND project = pb", []string{"Doing"}, []string{"В работе", "In Progress"}},
		{"project = nope AND status = |", []string{"In Progress"}, []string{"В работе"}},
		{"status = |", []string{"In Progress"}, nil},
	} {
		res := sg(t, s, c.q)
		for _, w := range c.has {
			if find(res, w) == nil {
				t.Errorf("%q: нет %q среди %v", c.q, w, texts(res))
			}
		}
		for _, w := range c.lack {
			if find(res, w) != nil {
				t.Errorf("%q: лишнее %q среди %v", c.q, w, texts(res))
			}
		}
	}
}

// One label "Testing" under different keys: the number counts by key, the link searches by label.
func TestStatusNumbersMatchTheirSearchEqualLabels(t *testing.T) {
	s := store.NewTestStore(t)
	qaWF(t, s, "pa", "QA A", "testing", "Testing")
	qaWF(t, s, "pb", "QA B", "qa", "Testing")
	store.Mk(t, s, "a1", func(n *store.NewTask) { n.Project = "pa" }, store.WithStatus("testing"))
	store.Mk(t, s, "b1", func(n *store.NewTask) { n.Project = "pb" }, store.WithStatus("qa"))
	store.Mk(t, s, "b2", func(n *store.NewTask) { n.Project = "pb" }, store.WithStatus("qa"))
	rep, err := service.New(s).Reports().Status(context.Background(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range rep.Counters {
		if c.Marker || (c.Key != "testing" && c.Key != "qa") {
			continue
		}
		if got := statusTotal(t, s, c.Href); got != c.N {
			t.Errorf("статус %q: число %d, а поиск %q даёт %d", c.Key, c.N, c.Href, got)
		}
	}
}
