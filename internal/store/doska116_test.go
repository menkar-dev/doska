package store

import (
	"context"
	"testing"
)

// Удалённая задача в составе закрытого спринта — не скрытая: «частично» только при невидимых.
func TestDeletedMemberIsNotHiddenDOSKA116(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	sp := MkSprint(t, s, "infra", "Общий", 0)
	in := func(project string) func(*NewTask) {
		return func(n *NewTask) { n.Project = project; n.Sprint = "Общий" }
	}
	Mk(t, s, "видимая", in("infra"))
	gone := Mk(t, s, "удалённая", in("infra"))
	if _, err := s.StartSprint(ctx, sp.ID, SprintInput{Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CompleteSprint(ctx, sp.ID, CompleteInput{MoveTo: "backlog", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	MustExec(t, s.DB, `DELETE FROM tasks WHERE id = ?`, gone)
	partial := func(project string) bool {
		t.Helper()
		viewer := WithPrincipal(ctx, &Principal{UserID: 99, Name: "v", Roles: map[string]string{project: "viewer"}})
		got, err := scanSprints(viewer, s.DB, "s.id = ?", sp.ID)
		if err != nil || len(got) != 1 {
			t.Fatalf("спринт: %v %v", got, err)
		}
		return got[0].Partial
	}
	if partial("infra") {
		t.Error("всё видно, а спринт назван частичным")
	}
	if !partial("tracker") {
		t.Error("состав скрыт, а спринт назван полным")
	}
}
