package service

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

func TestStatusNamesProjectAndDefaultWorkflow(t *testing.T) {
	st, err := store.OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	svc := New(st)
	w, err := svc.Workflows().Create(ctx, WorkflowInputDTO{Name: "Alt", Author: "test", Statuses: []StatusDTO{
		{Key: "ice", Label: "Icebox", Category: "backlog"},
		{Key: "doing", Label: "Doing", Category: "active"},
		{Key: "shipped", Label: "Shipped", Category: "done"},
	}})
	store.Must(t, err)
	store.Must(t, store.ErrOnly(st.CreateProject(ctx, store.ProjectInput{Key: "alt", WorkflowID: w.ID, Author: "test"})))
	if got := svc.Workflows().StatusNames(context.Background(), "alt", i18n.LangEN)["backlog"]; got != "Icebox" {
		t.Errorf("проект: %q", got)
	}
	def, err := svc.Workflows().ProjectModel(ctx, "")
	store.Must(t, err)
	if got := svc.Workflows().StatusNames(context.Background(), "", i18n.LangEN)["backlog"]; got != def.FirstOf("backlog").Label {
		t.Errorf("процесс по умолчанию: %q", got)
	}
	// Неизвестный проект — процесс по умолчанию, а не падение.
	if got := svc.Workflows().StatusNames(context.Background(), "nope", i18n.LangEN)["backlog"]; got != def.FirstOf("backlog").Label {
		t.Errorf("неизвестный проект: %q", got)
	}
}
