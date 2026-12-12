package store

import (
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

func TestStatusNamesProjectAndDefaultWorkflow(t *testing.T) {
	st, err := OpenMem(t, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	w, err := st.CreateWorkflow(ctx, WorkflowInput{Name: "Alt", Author: "test", Statuses: []workflow.WStatus{
		{Key: "ice", Label: "Icebox", Category: "backlog"},
		{Key: "doing", Label: "Doing", Category: "active"},
		{Key: "shipped", Label: "Shipped", Category: "done"},
	}})
	Must(t, err)
	Must(t, ErrOnly(st.CreateProject(ctx, ProjectInput{Key: "alt", WorkflowID: w.ID, Author: "test"})))
	if got := st.NamesOfProject(ctx, "alt", i18n.LangEN)["backlog"]; got != "Icebox" {
		t.Errorf("проект: %q", got)
	}
	def, _ := st.WorkflowOf(ctx, "")
	if got := st.NamesOfProject(ctx, "", i18n.LangEN)["backlog"]; got != def.FirstOf("backlog").Label {
		t.Errorf("процесс по умолчанию: %q", got)
	}
	// Неизвестный проект — процесс по умолчанию, а не падение.
	if got := st.NamesOfProject(ctx, "nope", i18n.LangEN)["backlog"]; got != def.FirstOf("backlog").Label {
		t.Errorf("неизвестный проект: %q", got)
	}
}
