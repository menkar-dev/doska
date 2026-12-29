package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
)

func TestCheckAttachDir(t *testing.T) {
	base := t.TempDir()
	db, bk := filepath.Join(base, "data"), filepath.Join(base, "data", "backups")
	for dir, bad := range map[string]bool{
		filepath.Join(base, "data", "attachments"): false,
		filepath.Join(base, "files"):               false,
		db:                                         true, // совпадает с каталогом базы
		bk:                                         true, // совпадает с каталогом копий
		base:                                       true, // содержит оба
	} {
		if err := CheckAttachDir(dir, db, bk); (err != nil) != bad {
			t.Errorf("%s: %v", dir, err)
		}
	}
}

func TestUnknownMentionAndPrune(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	id := Mk(t, s, "x", func(n *NewTask) { n.Author = Owner() })
	s.Comment(ctx, id, "claude-a", "@кто-угодно @api @неизвестно @владелец")
	var rows int
	s.DB.QueryRow(`SELECT COUNT(*) FROM notifications WHERE who <> ?`, Owner()).Scan(&rows)
	if rows != 0 {
		t.Fatalf("уведомления неизвестным: %d", rows)
	}
	if ns := inbox(t, s, Owner()); len(ns) != 1 || ns[0].Kind != "mention" {
		t.Fatalf("владелец: %+v", ns)
	}
	s.Comment(ctx, id, Owner(), "агенту")
	MustExec(t, s.DB, `UPDATE notifications SET at = '2020-01-01T00:00:00.000Z'`)
	if n, err := s.PruneNotifications(context.Background(), 90); err != nil || n != 1 {
		t.Fatalf("уборка непрочитанных агента: %d %v", n, err)
	}
	if u, _ := s.Unread(ctx, Owner()); u != 1 {
		t.Fatal("непрочитанное владельца убрано")
	}
}

func TestBulkWakesEveryWatcher(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	var ids []int64
	for i := 0; i < 3; i++ {
		id := Mk(t, s, fmt.Sprint("t", i), func(n *NewTask) { n.Author = Owner(); n.Assignee = "claude-a" })
		_, err := s.Watch(ctx, id, "claude-w", true)
		Must(t, err)
		ids = append(ids, id)
	}
	count := func(who string) int {
		var n int
		s.DB.QueryRow(`SELECT COUNT(*) FROM notifications WHERE who = ?`, who).Scan(&n)
		return n
	}
	before := map[string]int{Owner(): count(Owner()), "claude-a": count("claude-a"), "claude-w": count("claude-w")}
	_, err := s.BulkEdit(ctx, BulkInput{IDs: ids, Priority: "P0", Author: "claude-a"})
	Must(t, err)
	if d := count(Owner()) - before[Owner()]; d != 3 {
		t.Fatalf("владелец: +%d, ждали +3", d)
	}
	if d := count("claude-w") - before["claude-w"]; d != 3 {
		t.Fatalf("подписчик: +%d, ждали +3", d)
	}
	if d := count("claude-a") - before["claude-a"]; d != 0 {
		t.Fatalf("автор пакетной правки разбужен: +%d", d)
	}
}

func TestFlowRevOnlyOnRealChange(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	id := Mk(t, s, "x")
	rev := func() int {
		var n int
		s.DB.QueryRow(`SELECT n FROM flow_rev`).Scan(&n)
		return n
	}
	r0 := rev()
	_, err := s.Update(ctx, id, Patch{Title: Ptr("другой заголовок"), Author: "test"})
	Must(t, err)
	if rev() != r0 {
		t.Fatal("правка заголовка тронула счётчик flow")
	}
	SetStatus(t, s, id, "done")
	if rev() == r0 {
		t.Fatal("смена статуса не тронула счётчик flow")
	}
}
