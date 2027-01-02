package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Removing a parent writes an event to the former parent too.
func TestUnparentFromArchivedProjectRefused(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	Must(t, ErrOnly(s.CreateProject(ctx, ProjectInput{Key: "old", Author: "test"})))
	parent := Mk(t, s, "родитель в старом", func(n *NewTask) { n.Project = "old" })
	child := Mk(t, s, "задача в живом", func(n *NewTask) { n.Project = "infra" })
	if _, err := s.Update(ctx, child, Patch{Parent: Ptr("#" + Itoa(parent)), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	Must(t, ErrOnly(s.ArchiveProject(ctx, "old", true, "test")))
	before, _ := s.Get(ctx, parent)
	beforeLog := LogText(t, s, parent)

	if err := s.Unlink(ctx, child, "subtask_of", parent, "test"); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("DELETE связи с архивным: %v", err)
	}
	_, err := s.Update(ctx, child, Patch{Parent: Ptr(""), Author: "test"})
	if !errors.Is(err, i18n.ErrInvalid) || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("PATCH parent=null при архивном родителе: %v", err)
	}
	after, _ := s.Get(ctx, parent)
	if after.UpdatedAt != before.UpdatedAt || LogText(t, s, parent) != beforeLog {
		t.Fatal("в задачу архивного проекта записано событие")
	}
	if c, _ := s.Get(ctx, child); c.Parent != parent {
		t.Fatalf("родитель снят: %d", c.Parent)
	}
}
