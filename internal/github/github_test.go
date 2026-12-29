package github

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The cache forgets the oldest answers of the repository that asks, not everything.
func TestCacheEvictsTheOldest(t *testing.T) {
	var conditional bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conditional = r.Header.Get("If-None-Match") != ""
		w.Header().Set("ETag", `"1"`)
		if strings.HasSuffix(r.URL.Path, "/pulls") {
			fmt.Fprint(w, `[{"number":7,"author_association":"OWNER","head":{"sha":"abc"}}]`)
			return
		}
		fmt.Fprint(w, `{}`)
	}))
	defer s.Close()
	c, ctx := New(s.URL), context.Background()
	quiet := func() {
		got, err := c.Pulls(ctx, "t", "a/quiet")
		if err != nil || len(got) != 1 || got[0].Number != 7 || got[0].Association != "OWNER" || got[0].Head.SHA != "abc" {
			t.Fatalf("pulls: %+v %v", got, err)
		}
	}
	tests := func(sha int) {
		if _, err := c.Tests(ctx, "t", "a/busy", fmt.Sprint(sha)); err != nil {
			t.Fatal(err)
		}
	}
	quiet()
	for i := range 600 {
		tests(i)
	}
	quiet()
	if !conditional {
		t.Error("a busy repository took the answers of another")
	}
	tests(599)
	if !conditional {
		t.Error("the newest answer is forgotten")
	}
	tests(0)
	if conditional {
		t.Error("the oldest answer is kept")
	}
}
