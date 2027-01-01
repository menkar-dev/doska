package store

import (
	"context"
	"strings"
	"testing"
)

func TestUnblockedEventNotifiesAssigneeAndWatchers(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	in := func(n *NewTask) { n.Project = "infra" }
	blk := Mk(t, s, "Сделать миграцию", in)
	b := Mk(t, s, "Ждущая", in, func(n *NewTask) { n.Assignee = "claude-dev" })
	Must(t, s.Link(ctx, b, "blocked_by", blk, "test"))
	if _, err := s.Watch(ctx, b, "claude-qa", true); err != nil {
		t.Fatal(err)
	}
	tk, _ := s.Get(ctx, b)
	if len(tk.BlockedByOpen) != 1 || tk.BlockedByOpen[0] != "INF-1" || tk.BlockerRefs[0].Title != "Сделать миграцию" {
		t.Fatalf("маркер: %v %+v", tk.BlockedByOpen, tk.BlockerRefs)
	}
	before := tk.Status
	SetStatus(t, s, blk, "in_progress")
	SetStatus(t, s, blk, "done")
	log := LogText(t, s, b)
	if !strings.Contains(log, "Unblocked: INF-1 Сделать миграцию is Done") {
		t.Fatalf("журнал:\n%s", log)
	}
	got, _ := s.Get(ctx, b)
	if got.Status != before || len(got.BlockedByOpen) != 0 {
		t.Fatalf("статус %s (был %s), blocked_by_open %v", got.Status, before, got.BlockedByOpen)
	}
	for _, who := range []string{"claude-dev", "claude-qa"} {
		ns, _, err := s.Notifications(ctx, NotifyFilter{Who: who})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, n := range ns {
			found = found || (n.TaskID == b && strings.HasPrefix(n.Text, "Unblocked: INF-1"))
		}
		if !found {
			t.Fatalf("%s: нет уведомления о снятой блокировке: %+v", who, ns)
		}
	}
	if ns, _, _ := s.Notifications(ctx, NotifyFilter{Who: "test"}); len(ns) != 0 {
		t.Fatalf("автору пришло %d уведомлений", len(ns))
	}
	SetStatus(t, s, blk, "todo")
	if got, _ := s.Get(ctx, b); len(got.BlockedByOpen) != 1 || got.Status != before {
		t.Fatalf("переоткрытый блокер: %v, статус %s", got.BlockedByOpen, got.Status)
	}
}
