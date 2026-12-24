//go:build !pg

package web

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// Удалённое имя не возвращается после повторного открытия базы (миграции и посев при старте).
func TestDeletedAgentStaysDeletedAfterRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "board.db")
	st, err := store.OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	u, err := st.EnsureAgent(ctx, "bot-gone")
	if err != nil {
		t.Fatal(err)
	}
	store.Mk(t, st, "x", func(n *store.NewTask) { n.Author = "bot-gone" })
	if _, err := issue.CleanupAgents(ctx, st.UserUnits(), st.Now(), issue.CleanupInput{Action: issue.CleanupDelete, IDs: []int64{u.ID}}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	st, err = store.OpenFile(t, path, 0, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, found, err := st.UserRepo().UserByAuthor(ctx, "bot-gone"); err != nil || found {
		t.Fatalf("имя вернулось: %v %v", found, err)
	}
}
