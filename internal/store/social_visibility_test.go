package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Чтения записи журнала, учёта времени и вложения по номеру скрыты от того, кто не видит проект задачи, одним и тем же отказом.
func TestEntryReadsHiddenWithTask(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	f, err := NewFiles(t.TempDir(), 1024, 0)
	if err != nil {
		t.Fatal(err)
	}
	s.Files = f
	id := Mk(t, s, "x", func(n *NewTask) { n.Project = "infra" })
	c, err := s.Comment(ctx, id, "claude-a", "текст")
	if err != nil {
		t.Fatal(err)
	}
	w, err := s.LogWork(ctx, id, LogWorkInput{Time: "1h", Author: "claude-a"})
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Attach(ctx, id, "a.txt", "claude-a", strings.NewReader("a"))
	if err != nil {
		t.Fatal(err)
	}
	blind := WithPrincipal(ctx, &Principal{UserID: 99, Name: "v", Roles: map[string]string{}})
	_, attErr := s.Attachment(blind, a.ID)
	if !errors.Is(attErr, i18n.ErrNotFound) {
		t.Fatalf("вложение: %v", attErr)
	}
	_, ce := s.CommentEntry(blind, c.ID)
	_, we := s.Worklog(blind, w.ID)
	for name, err := range map[string]error{"запись": ce, "работа": we} {
		if err == nil || err.Error() != attErr.Error() {
			t.Errorf("%s: %v, ждали %v", name, err, attErr)
		}
	}
	if _, err := s.CommentEntry(ctx, c.ID); err != nil {
		t.Errorf("видимая запись: %v", err)
	}
	if _, err := s.Worklog(ctx, w.ID); err != nil {
		t.Errorf("видимая работа: %v", err)
	}
}
