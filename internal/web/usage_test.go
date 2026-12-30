package web

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

type noOutgoing struct{ calls *atomic.Int64 }

func (n noOutgoing) RoundTrip(*http.Request) (*http.Response, error) {
	n.calls.Add(1)
	return nil, errors.New("no outgoing requests")
}

func TestUsageCounting(t *testing.T) {
	e := newSecondEnv(t, testSecretKey)
	e.account(t, "anna", "member")
	owner := e.signIn(t, "owner", "owner-password-1")
	anna := e.signIn(t, "anna", "anna-password-1")

	own := &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone(),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var outgoing atomic.Int64
	was := http.DefaultTransport
	http.DefaultTransport = noOutgoing{&outgoing}
	t.Cleanup(func() { http.DefaultTransport = was })

	do := func(method, path, body string, c *http.Cookie, hdr ...string) int {
		t.Helper()
		req, _ := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if c != nil {
			req.AddCookie(c)
		}
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		resp, err := own.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		io.Copy(io.Discard, resp.Body)
		return resp.StatusCode
	}
	page := func(path string, c *http.Cookie) int {
		t.Helper()
		return do("GET", path, "", c, "Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	}
	total := func(name, audience string) (n int) {
		t.Helper()
		if err := e.svc.Usage().Flush(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := e.st.DB.QueryRow(`SELECT COALESCE(SUM(n), 0) FROM usage_counters WHERE name = ? AND audience = ?`, name, audience).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	rows := func() (n int) {
		t.Helper()
		e.svc.Usage().Flush(context.Background())
		if err := e.st.DB.QueryRow(`SELECT COUNT(*) FROM usage_counters`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	bearer := []string{"Authorization", "Bearer " + usersToken}

	// off: nothing is written, by pages, agents or the endpoint
	page("/backlog", owner)
	do("GET", "/api/v1/issues", "", nil, bearer...)
	if code := do("POST", "/api/v1/usage/counts", `{"counts":{"use.fold_all":1}}`, anna); code != 200 {
		t.Fatalf("a batch while off: %d", code)
	}
	if rows() != 0 {
		t.Fatal("written while off")
	}

	if code := do("PUT", "/api/v1/usage/settings", `{"enabled":true}`, anna); code != 403 {
		t.Fatalf("a member turns it on: %d", code)
	}
	if code := do("PUT", "/api/v1/usage/settings", `{"enabled":true}`, nil, bearer...); code != 403 {
		t.Fatalf("a token turns it on: %d", code)
	}
	if code := do("PUT", "/api/v1/usage/settings", `{"enabled":true}`, owner); code != 200 {
		t.Fatalf("on: %d", code)
	}

	// a page once; the refresh of the page is a fetch that asks for anything
	page("/backlog", anna)
	do("GET", "/backlog", "", anna, "Accept", "*/*")
	do("GET", "/backlog", "", anna, "Accept", "text/html", "Sec-Fetch-Dest", "empty")
	if n := total("screen.backlog", "people"); n != 1 {
		t.Fatalf("screen.backlog: %d", n)
	}
	page("/search?jql=text+~+%22nothing-like-this%22", anna)
	if a, b := total("use.jql", "people"), total("search.empty", "people"); a != 1 || b != 1 {
		t.Fatalf("jql %d, empty %d", a, b)
	}
	page("/browse/NONE-1", anna)
	if n := total("error.page", "people"); n != 1 {
		t.Fatalf("error.page: %d", n)
	}
	page("/backlog", nil) // no session: the way to the sign-in page
	if n := total("screen.backlog", "people"); n != 1 {
		t.Fatalf("without a session: %d", n)
	}

	do("GET", "/api/v1/issues?jql=text+~+%22nothing-like-this%22", "", nil, bearer...)
	do("GET", "/api/v1/projects", "", anna)
	if a, b := total("api.read", "agents"), total("api.jql", "agents"); a != 1 || b != 1 {
		t.Fatalf("agents: read %d, jql %d", a, b)
	}
	if total("api.read", "people") != 0 {
		t.Fatal("agents and people are mixed")
	}

	for body, want := range map[string]int{
		`{"counts":{"use.fold_all":2}}`:     200,
		`{"counts":{"Alpha project":1}}`:    400,
		`{"counts":{"screen.board":1}}`:     400,
		`{"counts":{"use.fold_all":1000}}`:  400,
		`{"counts":{},"text":"something"}`:  400,
		`{"counts":{"use.fold_all":"two"}}`: 400,
	} {
		if code := do("POST", "/api/v1/usage/counts", body, anna); code != want {
			t.Fatalf("%s: %d, want %d", body, code, want)
		}
	}
	if code := do("POST", "/api/v1/usage/counts", `{"counts":{"use.fold_all":1}}`, nil); code != 401 {
		t.Fatalf("no sign-in: %d", code)
	}
	if code := do("POST", "/api/v1/usage/counts", `{"counts":{"use.fold_all":1}}`, nil, bearer...); code != 403 {
		t.Fatalf("a token: %d", code)
	}
	if code := do("POST", "/api/v1/usage/counts", `{"counts":{"use.fold_all":1}}`, anna, "Sec-Fetch-Site", "cross-site"); code != 403 {
		t.Fatalf("another site: %d", code)
	}
	if n := total("use.fold_all", "people"); n != 2 {
		t.Fatalf("use.fold_all: %d", n)
	}

	if code := page("/settings/usage", anna); code != 403 {
		t.Fatalf("the page for a member: %d", code)
	}
	if code := page("/settings/usage", owner); code != 200 {
		t.Fatalf("the page: %d", code)
	}
	if code := do("DELETE", "/api/v1/usage", "", anna); code != 403 {
		t.Fatalf("delete by a member: %d", code)
	}
	if code := do("DELETE", "/api/v1/usage", "", owner); code != 200 || rows() != 0 {
		t.Fatalf("delete: %d", code)
	}
	if n := outgoing.Load(); n != 0 {
		t.Fatalf("%d outgoing requests", n)
	}
}
