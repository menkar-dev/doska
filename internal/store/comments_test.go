package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

func TestCommentEditDeleteRules(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	id := Mk(t, s, "x", func(n *NewTask) { n.Author = Owner() })
	mine, _ := s.Comment(ctx, id, "claude-a", "первый вариант")
	owners, _ := s.Comment(ctx, id, Owner(), "слово владельца")
	var event int64
	s.DB.QueryRow(`SELECT id FROM entries WHERE task_id = ? AND kind = 'event' LIMIT 1`, id).Scan(&event)

	// По токену: своё — да; чужое и владельца — 403; событие — 400.
	if _, err := s.EditComment(ctx, mine.ID, "claude-b", "чужое", false); !errors.Is(err, i18n.ErrForbidden) {
		t.Fatalf("чужое: %v", err)
	}
	if _, err := s.EditComment(ctx, owners.ID, "claude-a", "подмена", false); !errors.Is(err, i18n.ErrForbidden) {
		t.Fatalf("владельца: %v", err)
	}
	if _, err := s.EditComment(ctx, event, Owner(), "переписать историю", true); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("событие: %v", err)
	}
	other := Mk(t, s, "другая")
	s.Comment(ctx, other, "claude-z", "я есть на доске") // упоминают только известных
	e, err := s.EditComment(ctx, mine.ID, "claude-a", "второй вариант, @claude-z", false)
	Must(t, err)
	if e.Text != "второй вариант, @claude-z" || e.EditedAt == "" || e.Revisions != 1 {
		t.Fatalf("правка: %+v", e)
	}
	if ns := inbox(t, s, "claude-z"); len(ns) != 1 || ns[0].Kind != "mention" {
		t.Fatalf("новое упоминание при правке: %+v", ns)
	}
	// Владелец: чужое править нельзя, удалить — можно.
	if _, err := s.EditComment(ctx, mine.ID, Owner(), "владелец правит", true); !errors.Is(err, i18n.ErrForbidden) {
		t.Fatalf("владелец правит чужое: %v", err)
	}
	Must(t, s.DeleteComment(ctx, mine.ID, Owner(), true))
	if err := s.DeleteComment(ctx, mine.ID, Owner(), true); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("повторное удаление: %v", err)
	}
	if ns := inbox(t, s, "claude-z"); len(ns) != 0 {
		t.Fatal("уведомление об удалённом осталось")
	}
	d := mustDetail(t, s, id)
	var got *Entry
	for i := range d.Log {
		if d.Log[i].ID == mine.ID {
			got = &d.Log[i]
		}
	}
	if got == nil || got.Text != "" || got.DeletedBy != Owner() || len(got.History) != 2 ||
		got.History[0].Text != "первый вариант" || got.History[1].Action != "delete" || !strings.Contains(got.History[1].Text, "второй") {
		t.Fatalf("удалённый в журнале: %+v", got)
	}
	// База сама не даёт переписать событие.
	if _, err := s.DB.Exec(`UPDATE entries SET text = 'x' WHERE id = ?`, event); err == nil {
		t.Fatal("событие переписано мимо кода")
	}
	// Архивный проект: свои комментарии править можно (комментировать — можно).
	aid := Mk(t, s, "a", func(n *NewTask) { n.Project = "infra" })
	c, _ := s.Comment(ctx, aid, "claude-a", "в архиве")
	Must(t, ErrOnly(s.ArchiveProject(ctx, "infra", true, "test")))
	if _, err := s.EditComment(ctx, c.ID, "claude-a", "в архиве, исправлено", false); err != nil {
		t.Fatalf("правка в архиве: %v", err)
	}
	if _, err := s.EditComment(ctx, c.ID, "claude-a", "  ", false); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatal("пустой текст")
	}
}

func TestActivityFeedFilters(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	Must(t, ErrOnly(s.CreateProject(ctx, ProjectInput{Key: "web", Author: "test"})))
	a := Mk(t, s, "a", func(n *NewTask) { n.Project = "infra" })
	b := Mk(t, s, "b", func(n *NewTask) { n.Project = "web" })
	for i := 0; i < 5; i++ {
		s.Comment(ctx, a, "claude-a", fmt.Sprint("a", i))
		s.Comment(ctx, b, "claude-b", fmt.Sprint("b", i))
	}
	items, more, err := s.Activity(ctx, ActivityFilter{Project: "infra", Kind: "comment", Limit: 3})
	Must(t, err)
	if len(items) != 3 || !more || items[0].Text != "a4" || items[0].TaskKey == "" {
		t.Fatalf("первая страница: %d %v %+v", len(items), more, items[0])
	}
	next, more, _ := s.Activity(ctx, ActivityFilter{Project: "infra", Kind: "comment", Limit: 3, Before: items[2].ID})
	if len(next) != 2 || more || next[1].Text != "a0" {
		t.Fatalf("вторая страница: %d %v", len(next), more)
	}
	byB, _, _ := s.Activity(ctx, ActivityFilter{Author: "claude-b", Limit: 50})
	if len(byB) != 5 {
		t.Fatalf("по автору: %d", len(byB))
	}
	Must(t, ErrOnly(s.ArchiveProject(ctx, "web", true, "test")))
	all, _, _ := s.Activity(ctx, ActivityFilter{Kind: "comment", Limit: 50})
	if len(all) != 5 {
		t.Fatalf("архивный проект в общей ленте: %d", len(all))
	}
	if web, _, _ := s.Activity(ctx, ActivityFilter{Project: "web", Kind: "comment"}); len(web) != 5 {
		t.Fatalf("архивный проект по имени: %d", len(web))
	}
	if _, _, err := s.Activity(ctx, ActivityFilter{Kind: "x"}); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatal("kind=x")
	}
	if _, _, err := s.Activity(ctx, ActivityFilter{Project: "nope"}); !errors.Is(err, i18n.ErrNotFound) {
		t.Fatalf("неизвестный проект: %v", err)
	}
}

func TestMigration17EntryHistory(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	dir := t.TempDir()
	path := filepath.Join(dir, "v16.db")
	db := MigrateTo(t, path, 16)
	db.Close()
	s, err := OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("миграция v16 → v17: %v", err)
	}
	defer s.Close()
	if snaps, _ := filepath.Glob(filepath.Join(dir, "backups", "premigration-schema-v16-*.db")); len(snaps) != 1 {
		t.Fatalf("снимок: %v", snaps)
	}
}
