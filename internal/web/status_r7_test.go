package web

import (
	"context"
	"net/url"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// statusWF — процесс с очередью, ревью, двумя «ждёт» и двумя активными.
func statusWF(t *testing.T, s *store.Store, project string) {
	t.Helper()
	ctx := context.Background()
	wf, err := s.CreateWorkflow(ctx, store.WorkflowInput{Name: "Статус " + project, Author: "test", Statuses: []workflow.WStatus{
		{Key: "todo", Label: "Backlog", Category: "backlog"},
		{Key: "ready", Label: "Ready", Category: "active", Queue: true},
		{Key: "in_progress", Label: "In Progress", Category: "active"},
		{Key: "testing", Label: "Verification", Category: "active"}, // не «Testing»: совпадение подписей с qa — баг
		{Key: "review", Label: "Review", Category: "active"},
		{Key: "waiting_owner", Label: "Wait owner", Category: "waiting", WaitsOwner: true},
		{Key: "waiting_device", Label: "Wait device", Category: "waiting"},
		{Key: "done", Label: "Done", Category: "done"},
		{Key: "cancelled", Label: "Cancelled", Category: "cancelled"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, store.ProjectInput{Key: project, WorkflowID: wf.ID, Author: "test"}); err != nil {
		t.Fatal(err)
	}
}

func statusTotal(t *testing.T, s *store.Store, href string) int {
	t.Helper()
	u, err := url.Parse(href)
	if err != nil || u.Path != "/search" {
		t.Fatalf("ссылка %q: %v", href, err)
	}
	res, err := s.Search(context.Background(), store.SearchInput{JQL: u.Query().Get("jql")})
	if err != nil {
		t.Fatalf("поиск по %q: %v", href, err)
	}
	return res.Total
}
