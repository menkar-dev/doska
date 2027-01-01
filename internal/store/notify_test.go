package store

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func inbox(t *testing.T, s *Store, who string) []*Notification {
	t.Helper()
	ns, _, err := s.Notifications(context.Background(), NotifyFilter{Who: who, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	return ns
}

func whoWatches(t *testing.T, s *Store, id int64) []string {
	t.Helper()
	ws, err := s.Watchers(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, w := range ws {
		out = append(out, w.Who)
	}
	return out
}

func TestWatchersAndNotificationsFlow(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	n := NewTask{Title: "x", Author: Owner(), Assignee: "claude-a"}
	task, err := s.Create(ctx, n)
	Must(t, err)
	id := task.ID
	if w := whoWatches(t, s, id); !reflect.DeepEqual(w, []string{Owner(), "claude-a"}) {
		t.Fatalf("наблюдатели после создания: %q", w)
	}
	if ns := inbox(t, s, "claude-a"); len(ns) != 1 || !strings.HasPrefix(ns[0].Text, "Created") {
		t.Fatalf("исполнитель не разбужен созданием: %+v", ns)
	}
	if ns := inbox(t, s, Owner()); len(ns) != 0 {
		t.Fatalf("автора будить не надо: %+v", ns)
	}
	_, err = s.Comment(ctx, id, "claude-b", "готово, @owner посмотри")
	Must(t, err)
	ns := inbox(t, s, Owner())
	if len(ns) != 1 || ns[0].Kind != "mention" || ns[0].EntryKind != "comment" || ns[0].Author != "claude-b" {
		t.Fatalf("упоминание owner: %+v", ns)
	}
	if !contains(whoWatches(t, s, id), "claude-b") {
		t.Fatal("комментатор не следит")
	}
	_, err = s.Update(ctx, id, Patch{Assignee: Ptr("claude-c"), Author: Owner()})
	Must(t, err)
	if ns := inbox(t, s, "claude-c"); len(ns) != 1 || !strings.Contains(ns[0].Text, "Assignee") {
		t.Fatalf("новый исполнитель: %+v", ns)
	}
	// An unknown name is nobody: @claude-d has to appear on the board first.
	_, err = s.Update(ctx, id, Patch{Description: Ptr("спросить @claude-d"), Author: Owner()})
	Must(t, err)
	if ns := inbox(t, s, "claude-d"); len(ns) != 0 {
		t.Fatalf("неизвестного разбудили: %+v", ns)
	}
	s.Comment(ctx, Mk(t, s, "другая"), "claude-d", "привет")
	_, err = s.Update(ctx, id, Patch{Description: Ptr("спросить"), Author: Owner()})
	Must(t, err)
	_, err = s.Update(ctx, id, Patch{Description: Ptr("спросить @claude-d"), Author: Owner()})
	Must(t, err)
	_, err = s.Update(ctx, id, Patch{Description: Ptr("спросить @claude-d\n\nещё абзац"), Author: Owner()})
	Must(t, err)
	if ns := inbox(t, s, "claude-d"); len(ns) != 1 || ns[0].Kind != "mention" {
		t.Fatalf("упоминание в описании: %+v", ns)
	}
	_, err = s.Watch(ctx, id, "claude-a", false)
	Must(t, err)
	before := len(inbox(t, s, "claude-a"))
	_, err = s.Comment(ctx, id, Owner(), "ещё")
	Must(t, err)
	if len(inbox(t, s, "claude-a")) != before {
		t.Fatal("отписавшийся разбужен")
	}
	unread, _ := s.Unread(ctx, "claude-b")
	if unread == 0 {
		t.Fatal("у claude-b нет непрочитанных")
	}
	other := inbox(t, s, "claude-c")[0].ID
	if n, _ := s.MarkRead(ctx, "claude-b", []int64{other}, false); n != 0 {
		t.Fatal("отметил чужое")
	}
	if n, _ := s.MarkRead(ctx, "claude-b", nil, true); n != unread {
		t.Fatalf("все свои: %d из %d", n, unread)
	}
	if u, _ := s.Unread(ctx, "claude-b"); u != 0 {
		t.Fatal("остались непрочитанные")
	}
	// The trigger wakes watchers, whatever the code path.
	_, err = s.BulkEdit(ctx, BulkInput{IDs: []int64{id}, Priority: "P0", Author: "claude-e"})
	Must(t, err)
	if ns := inbox(t, s, Owner()); !strings.Contains(ns[0].Text, "Priority") {
		t.Fatalf("пакетная правка не разбудила: %+v", ns[0])
	}
	pid := Mk(t, s, "в архиве", func(n *NewTask) { n.Project = "infra"; n.Author = Owner() })
	Must(t, ErrOnly(s.ArchiveProject(ctx, "infra", true, "test")))
	_, err = s.Watch(ctx, pid, "claude-f", true)
	Must(t, err)
	_, err = s.Comment(ctx, pid, "claude-g", "вопрос")
	Must(t, err)
	if len(inbox(t, s, "claude-f")) != 1 {
		t.Fatal("архивный: подписчик не разбужен")
	}
	MustExec(t, s.DB, `UPDATE notifications SET read_at = '2020-01-01T00:00:00.000Z' WHERE who = 'claude-b'`)
	if n, err := s.PruneNotifications(context.Background(), 90); err != nil || n == 0 {
		t.Fatalf("уборка: %d %v", n, err)
	}
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}
