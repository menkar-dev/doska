package jql

import (
	"context"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// DOSKA-132: общий ключ статуса в двух процессах — подсказка показывает подпись только первого.
func TestDoska132SharedStatusKeyLabels(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	mk := func(name, label, key string) {
		wf, err := s.CreateWorkflow(ctx, store.WorkflowInput{
			Name: name,
			Statuses: []workflow.WStatus{
				{Key: "backlog", Label: "Backlog", Category: "backlog"},
				{Key: "shared_x", Label: label, Category: "active"},
				{Key: "done", Label: "Done", Category: "done"},
			},
			Transitions: []workflow.Transition{{From: "backlog", To: "shared_x"}, {From: "shared_x", To: "done"}},
			Author:      "test",
		})
		store.Must(t, err)
		store.Must(t, store.ErrOnly(s.CreateProject(ctx, store.ProjectInput{Key: key, WorkflowID: wf.ID, Author: "test"})))
	}
	mk("Процесс А", "Alpha Work", "pa")
	mk("Процесс Б", "Beta Work", "pb")

	// С project в запросе подпись берётся из процесса проекта — работает.
	r := sg(t, s, "project = pb AND status = |")
	if find(r, "Beta Work") == nil || find(r, "Alpha Work") != nil {
		t.Errorf("со scope project=pb: %v", texts(r))
	}
	// Без project: ключ один, подписей две — должны быть видны обе (или хотя бы обе находимы по вводу).
	r = sg(t, s, "status = |")
	var got []string
	for _, x := range texts(r) {
		if strings.HasSuffix(x, " Work") {
			got = append(got, x)
		}
	}
	if len(got) != 2 {
		t.Errorf("status = |: подписи общего ключа shared_x: %v, ждали обе (Alpha Work, Beta Work)", got)
	}
	r = sg(t, s, "status = Beta|")
	if find(r, "Beta Work") == nil {
		t.Errorf("status = Beta|: подпись второго процесса не предложена: %v", texts(r))
	}
}
