//go:build testkit

package store

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/workflow"
)

// StrictFlow — процесс с ограниченными переходами для тестов:
// new → doing → review → shipped, review → doing, new/doing → dropped.
func StrictFlow() WorkflowInput {
	return WorkflowInput{
		Name: "Строгий",
		Statuses: []workflow.WStatus{
			{Key: "new", Label: "Новая", Category: "backlog"},
			{Key: "doing", Label: "Делаем", Category: "active"},
			{Key: "review", Label: "Ревью", Category: "waiting"},
			{Key: "shipped", Label: "Выкачено", Category: "done"},
			{Key: "dropped", Label: "Брошено", Category: "cancelled"},
		},
		Transitions: []workflow.Transition{
			{From: "new", To: "doing"}, {From: "doing", To: "review"}, {From: "review", To: "doing"}, {From: "review", To: "shipped"},
			{From: "new", To: "dropped"}, {From: "doing", To: "dropped"},
		},
		Author: "test",
	}
}

// FlowStore — хранилище с проектом infra («Стандартный») и strict («Строгий»).
func FlowStore(t *testing.T) (*Store, *workflow.Workflow) {
	t.Helper()
	s := NewTestStore(t)
	ctx := context.Background()
	wf, err := s.CreateWorkflow(ctx, StrictFlow())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "strict", WorkflowID: wf.ID, Author: "test"}); err != nil {
		t.Fatal(err)
	}
	return s, wf
}

func InStrict(n *NewTask) { n.Project = "strict" }

func Status(t *testing.T, s *Store, id int64) string {
	t.Helper()
	tk, err := s.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return tk.Status
}

func LogHas(t *testing.T, s *Store, id int64, sub string) bool {
	t.Helper()
	d, err := s.Detail(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range d.Log {
		if strings.Contains(e.Text, sub) {
			return true
		}
	}
	return false
}

func Itoa(id int64) string { return strconv.FormatInt(id, 10) }
