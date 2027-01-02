package web

import (
	"context"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

func TestJQLIsBlocked(t *testing.T) {
	s := store.NewTestStore(t)
	in := func(n *store.NewTask) { n.Project = "infra" }
	blk := store.Mk(t, s, "блокер", in)
	a := store.Mk(t, s, "ждёт", in)
	free := store.Mk(t, s, "свободна", in)
	store.Must(t, s.Link(context.Background(), a, "blocked_by", blk, "test"))
	for _, q := range []string{"is: blocked", "is:blocked", "IS: Blocked", "blocked = true", "status = blocked", `status = "Blocked"`, `status = "blocked"`, `status IN (blocked, done)`, "NOT blocked = false"} {
		if got := searchIDs(t, s, q); len(got) != 1 || got[0] != a {
			t.Errorf("%s: %v", q, got)
		}
	}
	for _, q := range []string{"NOT is: blocked", "blocked = false", "status != blocked", `status != "Blocked"`} {
		if got := searchIDs(t, s, q); !sameSet(got, []int64{blk, free}) {
			t.Errorf("%s: %v", q, got)
		}
	}
	if got := searchIDs(t, s, "is: blocked AND project = infra ORDER BY key"); len(got) != 1 {
		t.Errorf("с AND: %v", got)
	}
	for _, q := range []string{"is: stuck", `status IN ("Blocked", "nothing-here")`} {
		if _, err := s.Search(context.Background(), store.SearchInput{JQL: q}); err == nil {
			t.Errorf("%s принято", q)
		}
	}
	saved, err := s.CreateFilter(context.Background(), store.FilterInput{Name: store.Ptr("held"), JQL: store.Ptr(`status = "Blocked"`), Author: "test"})
	store.Must(t, err)
	if res, err := s.Search(context.Background(), store.SearchInput{Filter: saved}); err != nil || res.Count != 1 {
		t.Errorf("фильтр: %+v %v", res, err)
	}
	if _, err := s.List(context.Background(), store.Filter{Status: []string{"blocked"}}); err == nil || !strings.Contains(err.Error(), "is: blocked") {
		t.Errorf("status=blocked: %v", err)
	}
	store.SetStatus(t, s, blk, "done")
	if got := searchIDs(t, s, "is: blocked"); len(got) != 0 {
		t.Errorf("после закрытия блокера: %v", got)
	}
	if l := store.MustList(t, s, store.Filter{Blocked: true}); len(l) != 0 {
		t.Errorf("filter blocked: %d", len(l))
	}
}
