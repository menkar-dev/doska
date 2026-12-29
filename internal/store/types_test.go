package store

import (
	"context"
	"testing"
)

func TestTypeRules(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	epic := Mk(t, s, "Эпик", func(n *NewTask) { n.Type = "epic"; n.Project = "infra" })
	child := Mk(t, s, "В эпике", func(n *NewTask) { n.Parent = epic; n.Project = "infra" })
	sub := Mk(t, s, "Под задачей", func(n *NewTask) { n.Parent = child; n.Project = "infra" })
	if c, _ := s.Get(ctx, child); c.Type != "task" {
		t.Fatalf("ребёнок эпика по умолчанию — task, а %s", c.Type)
	}
	if c, _ := s.Get(ctx, sub); c.Type != "subtask" {
		t.Fatalf("ребёнок задачи по умолчанию — subtask, а %s", c.Type)
	}
	bad := []struct {
		name string
		do   func() error
	}{
		{"подзадача прямо в эпике", func() error {
			_, err := s.Create(ctx, NewTask{Title: "x", Type: "subtask", Parent: epic, Author: "test"})
			return err
		}},
		{"эпик с родителем", func() error {
			_, err := s.Create(ctx, NewTask{Title: "x", Type: "epic", Parent: child, Author: "test"})
			return err
		}},
		{"задача с детьми → подзадача", func() error {
			_, err := s.Update(ctx, child, Patch{Type: Ptr("subtask"), Author: "test"})
			return err
		}},
		{"ребёнок → эпик", func() error {
			_, err := s.Update(ctx, child, Patch{Type: Ptr("epic"), Author: "test"})
			return err
		}},
		{"подзадаче — ребёнка", func() error { return s.Link(ctx, sub, "parent_of", Mk(t, s, "y"), "test") }},
		{"неизвестный тип", func() error {
			_, err := s.Update(ctx, child, Patch{Type: Ptr("feature"), Author: "test"})
			return err
		}},
	}
	for _, b := range bad {
		if err := b.do(); err == nil {
			t.Errorf("%s: прошло", b.name)
		}
	}
	if c, _ := s.Get(ctx, child); c.Type != "task" || c.Parent != epic {
		t.Fatalf("после отказов: %+v", c)
	}
	if _, err := s.Update(ctx, sub, Patch{Type: Ptr("баг"), Author: "test"}); err != nil {
		t.Fatalf("русское имя типа: %v", err)
	}
	if !LogHas(t, s, sub, "Type: Subtask → Bug") {
		t.Fatal("смена типа не в журнале")
	}
	if got := MustList(t, s, Filter{Type: []string{"bug", "epic"}}); len(got) != 2 {
		t.Fatalf("фильтр по типу: %d", len(got))
	}
}

func TestKeysSurviveMoveAndPrefixChange(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "release", Prefix: Ptr("rel"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "dup", Prefix: Ptr("REL"), Author: "test"}); err == nil {
		t.Fatal("занятый префикс принят")
	}
	if _, err := s.CreateProject(ctx, ProjectInput{Key: "bad", Prefix: Ptr("1X"), Author: "test"}); err == nil {
		t.Fatal("префикс с цифры принят")
	}
	a := Mk(t, s, "a", func(n *NewTask) { n.Project = "infra" })
	b := Mk(t, s, "b", func(n *NewTask) { n.Project = "infra" })
	if tb, _ := s.Get(ctx, b); tb.Key != "INF-2" {
		t.Fatalf("ключ второй задачи: %q", tb.Key)
	}
	moved, err := s.Update(ctx, a, Patch{Project: Ptr("release"), Author: "test"})
	if err != nil || moved.Key != "REL-1" {
		t.Fatalf("перенос: %v %+v", err, moved)
	}
	if !LogHas(t, s, a, "Key: INF-1 → REL-1") {
		t.Fatal("смена ключа не в журнале")
	}
	c := Mk(t, s, "c", func(n *NewTask) { n.Project = "infra" })
	if tc, _ := s.Get(ctx, c); tc.Key != "INF-3" {
		t.Fatalf("после переноса новый номер: %q", tc.Key)
	}
	for _, ref := range []string{"INF-1", "inf-1", "REL-1", "#" + Itoa(a), Itoa(a)} {
		if id, err := s.Resolve(ctx, ref); err != nil || id != a {
			t.Errorf("%s → %d %v", ref, id, err)
		}
	}
	if _, err := s.UpdateProject(ctx, "infra", ProjectInput{Prefix: Ptr("ops"), Author: "test"}); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"OPS-2", "INF-2"} {
		if id, err := s.Resolve(ctx, ref); err != nil || id != b {
			t.Errorf("после смены префикса %s → %d %v", ref, id, err)
		}
	}
	if _, err := s.Resolve(ctx, "OPS-99"); err == nil {
		t.Fatal("несуществующий ключ нашёлся")
	}
	free := Mk(t, s, "без проекта")
	if tf, _ := s.Get(ctx, free); tf.Key != "" || tf.Handle() != "#"+Itoa(free) {
		t.Fatalf("задача без проекта: %+v", tf)
	}
	Must(t, s.Link(ctx, b, "relates_to", c, "test"))
	if _, err := s.ArchiveProject(ctx, "infra", true, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, b, Patch{Type: Ptr("bug"), Author: "test"}); err == nil {
		t.Fatal("тип задачи архивного проекта изменился")
	}
}
