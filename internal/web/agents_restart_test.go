package web

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

func TestDeletedAgentStaysDeletedAfterRestart(t *testing.T) {
	st, err := store.OpenMem(t, 0)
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
	url := store.PgURL(t, st)
	st.Close()
	st, err = store.OpenPG(url, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, found, err := st.UserRepo().UserByAuthor(ctx, "bot-gone"); err != nil || found {
		t.Fatalf("имя вернулось: %v %v", found, err)
	}
}
