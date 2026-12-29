package github_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/github"
	"github.com/menkar-dev/doska/internal/github/githubtest"
	"github.com/menkar-dev/doska/internal/gitserver/gitservertest"
)

func TestContract(t *testing.T) {
	gitservertest.Run(t, gitservertest.Connector{Token: githubtest.Token, Connect: func(t *testing.T, w *gitservertest.World) gitservertest.Server {
		return github.New(githubtest.Start(t, w).URL)
	}})
}

func TestLinks(t *testing.T) {
	c := github.New(github.API)
	for _, in := range []string{"git@github.com:lydia/greenhouse-api.git", "github.com/lydia/greenhouse-api", "http://www.github.com/lydia/greenhouse-api",
		"https://github.com/lydia/greenhouse-api/tree/main/docs", "ssh://git@github.com/lydia/greenhouse-api", "https://github.com/lydia/greenhouse-api?tab=readme"} {
		if got, ok := c.ParseRepo(in); !ok || got != "lydia/greenhouse-api" {
			t.Errorf("%q: %q %v", in, got, ok)
		}
	}
	for _, in := range []string{"https://github.com.evil.example/a/b", "https://evil.example/github.com/a/b", "a/b/c", "lydia/.", "https://github.com/a"} {
		if got, ok := c.ParseRepo(in); ok {
			t.Errorf("%q accepted as %q", in, got)
		}
	}
}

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
	c, ctx := github.New(s.URL), context.Background()
	quiet := func() {
		got, err := c.Pulls(ctx, "t", "a/quiet")
		if err != nil || len(got) != 1 || got[0].Number != 7 || !got[0].Trusted || got[0].Head != "abc" {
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
