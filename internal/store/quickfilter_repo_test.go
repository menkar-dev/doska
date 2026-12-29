package store_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
	_ "github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/store"
)

type counted struct {
	store.Querier
	queries []string
}

func (c *counted) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	c.queries = append(c.queries, q)
	return c.Querier.QueryContext(ctx, q, args...)
}

func (c *counted) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	c.queries = append(c.queries, q)
	return c.Querier.QueryRowContext(ctx, q, args...)
}

func TestQuickFilterQueries(t *testing.T) {
	st, err := store.ExportOpenTest(t)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := issue.WithPrincipal(context.Background(), &issue.Principal{Name: "dev", Author: "dev"})
	sight := func(n int) int {
		c := &counted{Querier: st.DB}
		r := store.ExportQuickRepo(st, c)
		var fs []*issue.QuickFilter
		for i := range n {
			fs = append(fs, &issue.QuickFilter{ID: int64(i + 1), Project: "p", JQL: "type = bug"})
		}
		got, err := r.VisibleQuick(ctx, fs)
		if err != nil || len(got) != n {
			t.Fatalf("видимых %d из %d: %v", len(got), n, err)
		}
		return len(c.queries)
	}
	if one, ten := sight(1), sight(10); one != ten {
		t.Errorf("запросов на 1 фильтр %d, на 10 — %d", one, ten)
	}

	c := &counted{Querier: st.DB}
	r := store.ExportTaskRepo(st, c)
	into := map[string]int{}
	if _, err := r.List(context.Background(), store.Filter{Status: []string{"todo", "in_progress"}, CountByStatus: into}); err != nil {
		t.Fatal(err)
	}
	grouped := 0
	for _, q := range c.queries {
		if strings.Contains(q, "GROUP BY st.status_key") {
			grouped++
		} else if strings.Contains(q, "t.title") {
			t.Errorf("прочитан список карточек: %s", q)
		}
	}
	if grouped != 1 {
		t.Errorf("группирующих запросов %d", grouped)
	}
}
