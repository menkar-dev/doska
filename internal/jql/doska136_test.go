package jql

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// dry_run отдаёт задачи в той же форме, что GET: теги, родитель, priority_label.
func TestDoska136DryRunTasksAreDecorated(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	store.Must(t, store.ErrOnly(s.CreateLabel(ctx, store.LabelInput{Key: "ui", Author: "test"})))
	epic := store.Mk(t, s, "эпик", func(n *store.NewTask) { n.Project = "infra"; n.Type = "epic" })
	id := store.Mk(t, s, "задача", func(n *store.NewTask) { n.Project = "infra"; n.Tags = []string{"ui"}; n.Priority = "P2" })
	store.Must(t, s.Link(ctx, epic, "parent_of", id, "test"))

	want, err := s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if want.Parent != epic || len(want.Tags) != 1 || want.PriorityLabel != "P2" {
		t.Fatalf("исходная GET-форма неожиданна: parent=%d tags=%v label=%q", want.Parent, want.Tags, want.PriorityLabel)
	}

	res, err := suggester(s).ApplyCommand(ctx, CommandInput{IDs: []int64{id}, Command: "priority P1", Author: "claude-qa", DryRun: true}, s.BulkEdit)
	if err != nil {
		t.Fatal(err)
	}
	got := res.Tasks[0]
	if got.Priority != 1 {
		t.Errorf("dry-run не применил приоритет: %d", got.Priority)
	}
	if got.Parent != epic {
		t.Errorf("dry-run: parent=%d, ждали %d", got.Parent, epic)
	}
	if len(got.Tags) != 1 || got.Tags[0] != "ui" {
		t.Errorf("dry-run: tags=%v, ждали [ui]", got.Tags)
	}
	if got.PriorityLabel != "P1" {
		t.Errorf("dry-run: priority_label=%q, ждали P1", got.PriorityLabel)
	}
}
