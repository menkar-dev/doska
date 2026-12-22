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
	// Непрочитанные агента старше 30 дней уходят, владельца — нет.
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

func TestMigration19DropsServiceWatchers(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v18.db")
	db := MigrateTo(t, path, 18)
	MustExec(t, db, `INSERT INTO projects(key, name, workflow_id, created_at) VALUES ('p', 'p', 1, 'x')`)
	MustExec(t, db, `INSERT INTO tasks(id, title, status, project, priority, rank, created_at, updated_at, search)
		VALUES (1, 't', 'todo', 'p', 2, 'm', '2026-01-01T00:00:00.000Z', '2026-01-01T00:00:00.000Z', 't')`)
	MustExec(t, db, `INSERT INTO entries(task_id, kind, author, text, at) VALUES (1, 'event', 'api', 'Создана', '2026-01-01T00:00:00.000Z')`)
	MustExec(t, db, `INSERT INTO watchers(task_id, who, since) VALUES (1, 'неизвестно', 'x'), (1, 'claude-b', 'x')`)
	db.Close()
	s, err := OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v18 → v19: %v", err)
	}
	defer s.Close()
	if snaps, _ := filepath.Glob(filepath.Join(dir, "backups", "premigration-schema-v18-*.db")); len(snaps) != 1 {
		t.Fatalf("снимок: %v", snaps)
	}
	if w := whoWatches(t, s, 1); len(w) != 1 || w[0] != "claude-b" {
		t.Fatalf("наблюдатели после чистки: %q", w)
	}
	// Запись без автора («api») больше не делает «api» наблюдателем.
	id, err := s.Create(context.Background(), NewTask{Title: "y"})
	Must(t, err)
	if w := whoWatches(t, s, id.ID); len(w) != 0 {
		t.Fatalf("api следит: %q", w)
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
