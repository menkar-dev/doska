package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Чтения записи журнала, учёта времени и вложения по номеру скрыты от того, кто не видит проект задачи, отказом
// «нет такой записи» с её же номером: номер задачи в отказе выдал бы, что запись есть и чья она.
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
	_, ce := s.CommentEntry(blind, c.ID)
	_, we := s.Worklog(blind, w.ID)
	for name, err := range map[string]error{"вложение": attErr, "запись": ce, "работа": we} {
		if !errors.Is(err, i18n.ErrNotFound) || i18n.ErrKey(err) != "err.nf.ref" {
			t.Errorf("%s: %v, ждали err.nf.ref", name, err)
		}
	}
	if _, err := s.CommentEntry(ctx, c.ID); err != nil {
		t.Errorf("видимая запись: %v", err)
	}
	if _, err := s.Worklog(ctx, w.ID); err != nil {
		t.Errorf("видимая работа: %v", err)
	}
}
