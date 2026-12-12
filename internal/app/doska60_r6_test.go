package app

import (
	"context"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// status = "Blocked" в кавычках читается как маркер, как и без них.
func TestJQLStatusBlockedQuotedR6(t *testing.T) {
	s := store.NewTestStore(t)
	ctx := context.Background()
	blocker := store.Mk(t, s, "Блокер", func(n *store.NewTask) { n.Project = "infra" })
	held := store.Mk(t, s, "Держат", func(n *store.NewTask) { n.Project = "infra"; n.BlockedBy = []int64{blocker} })
	store.Mk(t, s, "Свободная", func(n *store.NewTask) { n.Project = "infra" })
	want := searchIDs(t, s, "is: blocked")
	if len(want) != 1 || want[0] != held {
		t.Fatalf("is: blocked: %v", want)
	}
	for _, q := range []string{`status = "Blocked"`, `status = "blocked"`, `status = blocked`, `status IN ("Blocked", "nothing-here")`} {
		if q == `status IN ("Blocked", "nothing-here")` {
			// второе значение — настоящая ошибка, а не маркер
			if _, err := s.Search(ctx, store.SearchInput{JQL: q}); err == nil {
				t.Errorf("%s: ждали ошибку про nothing-here", q)
			}
			continue
		}
		if got := searchIDs(t, s, q); !sameSet(got, want) {
			t.Errorf("%s: %v, ждали %v", q, got, want)
		}
	}
	if got := searchIDs(t, s, `status != "Blocked"`); sameSet(got, want) || len(got) != 2 {
		t.Errorf(`status != "Blocked": %v`, got)
	}
	// Сохранённый фильтр с кавычками работает.
	f, err := s.CreateFilter(ctx, store.FilterInput{Name: store.Ptr("held"), JQL: store.Ptr(`status = "Blocked"`), Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := s.Search(ctx, store.SearchInput{Filter: store.Itoa(f.ID)}); err != nil || res.Count != 1 {
		t.Errorf("фильтр: %+v %v", res, err)
	}
	// REST/MCP status=blocked: ошибка подсказывает, чем заменить.
	if _, err := s.List(ctx, store.Filter{Status: []string{"blocked"}}); err == nil || !strings.Contains(err.Error(), "is: blocked") {
		t.Errorf("status=blocked: %v", err)
	}
}
