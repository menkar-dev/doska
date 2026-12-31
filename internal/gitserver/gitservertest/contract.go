package gitservertest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/gitserver"
)

// Connector starts a stub server showing the world and returns a connector talking to it. The stub fails the test on a
// request that writes or asks for code.
type Connector struct {
	// Token is one of the server's own kind, accepted by ValidToken.
	Token   string
	Connect func(t *testing.T, w *World) Server
}

// Server is what the set asks a connector for: the method set of the board's service.GitServer.
type Server interface {
	About() gitserver.About
	ValidToken(token string) bool
	ParseRepo(input string) (path string, ok bool)
	RepoURL(path string) string
	PullURL(path string, number int) (page, checks string)
	Check(ctx context.Context, token, path string) (gitserver.Access, error)
	Branches(ctx context.Context, token, path string, known map[string]string, most int) (gitserver.Branches, error)
	Pulls(ctx context.Context, token, path string) ([]gitserver.Pull, error)
	Pull(ctx context.Context, token, path string, number int) (gitserver.Pull, error)
	Tests(ctx context.Context, token, path, commit string) (gitserver.Tests, error)
}

const repo = "lydia/greenhouse-api"

// Run is the contract.
func Run(t *testing.T, c Connector) {
	ctx := context.Background()
	Token := c.Token
	start := func(t *testing.T) (*World, *Repo, Server) {
		w := New(Token)
		r := w.Repo(repo, 150)
		return w, r, c.Connect(t, w)
	}
	perms := []string{gitserver.PermBranches, gitserver.PermPulls, gitserver.PermRuns, gitserver.PermStatuses}

	t.Run("about", func(t *testing.T) {
		_, _, g := start(t)
		a := g.About()
		if a.ID == "" || a.Name == "" || len(a.Permissions) == 0 {
			t.Fatalf("about: %+v", a)
		}
		for _, p := range a.Permissions {
			if !slices.Contains(perms, p.ID) || p.Name == "" {
				t.Errorf("permission %+v", p)
			}
		}
		if g.ValidToken("") || !g.ValidToken(Token) {
			t.Error("ValidToken")
		}
		link := g.RepoURL(repo)
		for _, in := range []string{repo, " " + repo + " ", link, link + "/", link + ".git"} {
			if got, ok := g.ParseRepo(in); !ok || got != repo {
				t.Errorf("ParseRepo(%q) = %q %v", in, got, ok)
			}
		}
		for _, in := range []string{"", "lydia", "lydia/..", "../x", "a b/c", "https://elsewhere.example/" + repo, "lydia/x?y=/z/.."} {
			if got, ok := g.ParseRepo(in); ok && got != "lydia/x" {
				t.Errorf("ParseRepo(%q) accepted as %q", in, got)
			}
		}
		if page, checks := g.PullURL(repo, 5); page == "" || checks == "" {
			t.Error("PullURL")
		}
	})

	t.Run("check", func(t *testing.T) {
		w, r, g := start(t)
		r.Branch("work", 1000, "one")
		if _, err := g.Check(ctx, Token, ""); err != nil {
			t.Fatal(err)
		}
		if a, err := g.Check(ctx, Token, repo); err != nil || len(a.Missing) != 0 {
			t.Fatalf("%+v %v", a, err)
		}
		if _, err := g.Check(ctx, Token, "lydia/nowhere"); !errors.Is(err, gitserver.ErrNotFound) {
			t.Errorf("unknown repository: %v", err)
		}
		for _, p := range g.About().Permissions {
			w.Lock()
			w.Denied = map[string]bool{p.ID: true}
			w.Unlock()
			if a, err := g.Check(ctx, Token, repo); err != nil || !slices.Equal(a.Missing, []string{p.ID}) {
				t.Errorf("without %s: %+v %v", p.ID, a, err)
			}
		}
		if _, err := g.Check(ctx, Token+"x", repo); !errors.Is(err, gitserver.ErrToken) {
			t.Errorf("another token: %v", err)
		}
	})

	t.Run("branches", func(t *testing.T) {
		w, r, g := start(t)
		long := make([]string, 230)
		for i := range long {
			long[i] = fmt.Sprintf("step %d", 230-i)
		}
		r.Branch("long", 1000, long...)
		r.Branch("short", 2000, "second", "first")
		r.Branch("fresh", 3000) // nothing of its own yet
		got, err := g.Branches(ctx, Token, repo, nil, 10)
		if err != nil || !got.Complete || len(got.Items) != 3 {
			t.Fatalf("%+v %v", got.Items, err)
		}
		by := map[string]gitserver.Branch{}
		for _, b := range got.Items {
			by[b.Name] = b
		}
		if b := by["long"]; !b.Read || b.Total != 230 || len(b.Commits) == 0 || len(b.Commits) > 230 || b.Commits[0].Message != "step 230" {
			t.Errorf("long: total %d, listed %d", b.Total, len(b.Commits))
		}
		if b := by["short"]; b.Total != 2 || len(b.Commits) != 2 || b.Commits[0].SHA != SHA(2001) || b.Commits[0].Message != "second" ||
			b.Commits[0].Author != "Pat" || b.Head != SHA(2001) {
			t.Errorf("short: %+v", b)
		}
		if _, err := time.Parse(time.RFC3339, by["short"].Commits[0].At); err != nil {
			t.Errorf("date: %v", err)
		}
		if b := by["fresh"]; !b.Read || b.Total != 0 || len(b.Commits) != 0 {
			t.Errorf("fresh: %+v", b)
		}
		known := map[string]string{"long": by["long"].Head, "short": by["short"].Head}
		got, err = g.Branches(ctx, Token, repo, known, 10)
		if err != nil || len(got.Items) != 3 {
			t.Fatal(err)
		}
		for _, b := range got.Items {
			if b.Read != (b.Name == "fresh") {
				t.Errorf("%s read %v with a known head", b.Name, b.Read)
			}
		}
		got, err = g.Branches(ctx, Token, repo, nil, 1)
		if n := len(slices.DeleteFunc(got.Items, func(b gitserver.Branch) bool { return !b.Read })); err != nil || n != 1 {
			t.Errorf("most 1: read %d %v", n, err)
		}
		w.Lock()
		w.Denied[gitserver.PermBranches] = true
		w.Unlock()
		var missing gitserver.MissingError
		if _, err := g.Branches(ctx, Token, repo, nil, 10); !errors.As(err, &missing) || missing.Permission != gitserver.PermBranches {
			t.Errorf("denied: %v", err)
		}
	})

	t.Run("many branches", func(t *testing.T) {
		_, r, g := start(t)
		for i := range 150 {
			r.Branch(fmt.Sprintf("b-%03d", i), 10000+i, "work")
		}
		got, err := g.Branches(ctx, Token, repo, nil, 1)
		if err != nil || !got.Complete || len(got.Items) != 150 {
			t.Fatalf("%d listed, complete %v, %v", len(got.Items), got.Complete, err)
		}
	})

	t.Run("closed repository", func(t *testing.T) {
		w, _, g := start(t)
		w.Lock()
		w.Mode = "closed"
		w.Unlock()
		if _, err := g.Check(ctx, Token, repo); !errors.Is(err, gitserver.ErrNotFound) {
			t.Errorf("check: %v", err)
		}
		if _, err := g.Branches(ctx, Token, repo, nil, 10); !errors.Is(err, gitserver.ErrNotFound) {
			t.Errorf("branches: %v", err)
		}
	})

	t.Run("merged main", func(t *testing.T) {
		_, r, g := start(t)
		// the branch left the main one at 140 and merged its tip back in
		old := Branch{Name: "merged", Base: r.Main[0].SHA}
		a := Commit{SHA: SHA(4000), Message: "before the merge", Author: "Pat", Parents: []string{SHA(140)}}
		m := Commit{SHA: SHA(4001), Message: "merge main", Author: "Pat", Parents: []string{a.SHA, r.Main[0].SHA}}
		old.Own = []Commit{m, a}
		r.Branches = []Branch{old}
		got, err := g.Branches(ctx, Token, repo, nil, 10)
		if err != nil || len(got.Items) != 1 {
			t.Fatal(err)
		}
		if b := got.Items[0]; b.Total != 2 || len(b.Commits) != 2 || b.Commits[0].SHA != m.SHA || b.Commits[1].SHA != a.SHA {
			t.Errorf("main counted: %+v", b)
		}
	})

	t.Run("pulls", func(t *testing.T) {
		w, r, g := start(t)
		head := SHA(5000)
		r.Pulls = []Pull{
			{Number: 1, Title: "open", State: gitserver.Open, Branch: "a", Head: head},
			{Number: 2, Title: "merged", State: gitserver.Merged, Branch: "b", Head: head},
			{Number: 3, Title: "closed", State: gitserver.Closed, Branch: "c", Head: head},
			{Number: 4, Title: "stranger", State: gitserver.Open, Branch: "main", Head: head, Fork: true},
			{Number: 5, Title: "member", State: gitserver.Open, Branch: "main", Head: head, Fork: true, Member: true},
			{Number: 6, Title: "old", State: gitserver.Open, Branch: "d", Head: head, Unlisted: true},
		}
		got, err := g.Pulls(ctx, Token, repo)
		if err != nil || len(got) != 5 {
			t.Fatalf("%+v %v", got, err)
		}
		for i, want := range []gitserver.Pull{
			{Number: 1, Title: "open", State: gitserver.Open, Head: head, Branch: "a", Trusted: true},
			{Number: 2, Title: "merged", State: gitserver.Merged, Head: head, Branch: "b", Trusted: true},
			{Number: 3, Title: "closed", State: gitserver.Closed, Head: head, Branch: "c", Trusted: true},
			{Number: 4, Title: "stranger", State: gitserver.Open, Head: head},
			{Number: 5, Title: "member", State: gitserver.Open, Head: head, Trusted: true},
		} {
			if got[i] != want {
				t.Errorf("pull %d: %+v", want.Number, got[i])
			}
		}
		if p, err := g.Pull(ctx, Token, repo, 6); err != nil || p.Number != 6 {
			t.Errorf("by number: %+v %v", p, err)
		}
		if _, err := g.Pull(ctx, Token, repo, 99); !errors.Is(err, gitserver.ErrNotFound) {
			t.Errorf("gone: %v", err)
		}
		w.Lock()
		r.Pulls = nil
		w.Unlock()
		if got, err := g.Pulls(ctx, Token, repo); err != nil || got == nil || len(got) != 0 {
			t.Errorf("no pull requests: %#v %v", got, err)
		}
	})

	t.Run("tests", func(t *testing.T) {
		w, r, g := start(t)
		for i, want := range []gitserver.Tests{"", gitserver.Passed, gitserver.Failed, gitserver.Running} {
			r.Tests[SHA(6000+i)] = want
			if got, err := g.Tests(ctx, Token, repo, SHA(6000+i)); err != nil || got != want {
				t.Errorf("%q: %q %v", want, got, err)
			}
		}
		w.Lock()
		w.Denied[gitserver.PermRuns] = true
		w.Unlock()
		var missing gitserver.MissingError
		if got, err := g.Tests(ctx, Token, repo, SHA(6002)); !errors.As(err, &missing) || missing.Permission != gitserver.PermRuns || got != gitserver.Failed {
			t.Errorf("one of two: %q %v", got, err)
		}
	})

	t.Run("failures", func(t *testing.T) {
		var strayed atomic.Int32
		elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { strayed.Add(1) }))
		defer elsewhere.Close()
		w, _, g := start(t)
		w.Elsewhere = elsewhere.URL
		calls := map[string]func() error{
			"check":    func() error { _, err := g.Check(ctx, Token, repo); return err },
			"branches": func() error { _, err := g.Branches(ctx, Token, repo, nil, 10); return err },
			"pulls":    func() error { _, err := g.Pulls(ctx, Token, repo); return err },
			"pull":     func() error { _, err := g.Pull(ctx, Token, repo, 1); return err },
			"tests":    func() error { _, err := g.Tests(ctx, Token, repo, SHA(1)); return err },
		}
		for mode, is := range map[string]func(error) bool{
			"token": func(err error) bool { return errors.Is(err, gitserver.ErrToken) },
			"limit": func(err error) bool {
				var l gitserver.LimitError
				return errors.As(err, &l) && time.Until(l.Until) > time.Minute && time.Until(l.Until) <= 66*time.Minute
			},
			"broken": func(err error) bool { return errors.Is(err, gitserver.ErrNetwork) },
			"redirect": func(err error) bool {
				return errors.Is(err, gitserver.ErrNetwork) || errors.Is(err, gitserver.ErrNotFound)
			},
		} {
			w.Lock()
			w.Mode = mode
			w.Unlock()
			for name, call := range calls {
				if err := call(); err == nil || !is(err) {
					t.Errorf("%s, %s: %v", mode, name, err)
				}
			}
		}
		if strayed.Load() != 0 {
			t.Error("a redirect to another host was followed")
		}
	})
}
