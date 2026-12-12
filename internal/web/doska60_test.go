package web

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// JQL: is: blocked, blocked = true и прежний status = blocked читаются одинаково.
func TestJQLIsBlocked(t *testing.T) {
	s := store.NewTestStore(t)
	in := func(n *store.NewTask) { n.Project = "infra" }
	blk := store.Mk(t, s, "блокер", in)
	a := store.Mk(t, s, "ждёт", in)
	free := store.Mk(t, s, "свободна", in)
	store.Must(t, s.Link(context.Background(), a, "blocked_by", blk, "test"))
	for _, q := range []string{"is: blocked", "is:blocked", "IS: Blocked", "blocked = true", "status = blocked", `status IN (blocked, done)`, "NOT blocked = false"} {
		if got := searchIDs(t, s, q); len(got) != 1 || got[0] != a {
			t.Errorf("%s: %v", q, got)
		}
	}
	for _, q := range []string{"NOT is: blocked", "blocked = false", "status != blocked"} {
		if got := searchIDs(t, s, q); !sameSet(got, []int64{blk, free}) {
			t.Errorf("%s: %v", q, got)
		}
	}
	if got := searchIDs(t, s, "is: blocked AND project = infra ORDER BY key"); len(got) != 1 {
		t.Errorf("с AND: %v", got)
	}
	if _, err := s.Search(context.Background(), store.SearchInput{JQL: "is: stuck"}); err == nil {
		t.Error("is: stuck принято")
	}
	// Закрыли блокер — признак ушёл.
	store.SetStatus(t, s, blk, "done")
	if got := searchIDs(t, s, "is: blocked"); len(got) != 0 {
		t.Errorf("после закрытия блокера: %v", got)
	}
	// Filter.Blocked — только открытые блокеры.
	if l := store.MustList(t, s, store.Filter{Blocked: true}); len(l) != 0 {
		t.Errorf("filter blocked: %d", len(l))
	}
}
