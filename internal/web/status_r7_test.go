package web

import (
	"context"
	"net/url"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

func statusTotal(t *testing.T, s *store.Store, href string) int {
	t.Helper()
	u, err := url.Parse(href)
	if err != nil || u.Path != "/search" {
		t.Fatalf("ссылка %q: %v", href, err)
	}
	res, err := s.Search(context.Background(), store.SearchInput{JQL: u.Query().Get("jql")})
	if err != nil {
		t.Fatalf("поиск по %q: %v", href, err)
	}
	return res.Total
}
