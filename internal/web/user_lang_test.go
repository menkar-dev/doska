package web

import (
	"net/http"
	"strings"
	"testing"
)

// the language goes with the person to another browser; until it is chosen the browser decides
func TestLanguageBelongsToThePerson(t *testing.T) {
	srv, _ := usersServer(t)
	owner := mustLogin(t, srv, "owner", "owner-password-1")
	owner.want(t, "POST", "/api/v1/users", map[string]any{"username": "alice", "password": "alice-password-1"}, http.StatusCreated)
	alice := mustLogin(t, srv, "alice", "alice-password-1")
	see := func(s *sess, want string, opts ...reqOpt) {
		t.Helper()
		_, body := do(t, "GET", srv.URL+"/account", "", append(opts, withCk(s.cookie))...)
		if !strings.Contains(body, `<html lang="`+want+`"`) {
			t.Errorf("the page is not in %q: %.120s", want, body)
		}
	}
	inRussian := func(r *http.Request) { r.AddCookie(&http.Cookie{Name: langCookie, Value: "ru"}) }

	see(alice, "en")
	see(alice, "ru", inRussian)

	form := header("Content-Type", "application/x-www-form-urlencoded")
	resp, _ := do(t, "POST", srv.URL+"/lang", "lang=kk", form, withCk(alice.cookie))
	if c := resp.Cookies(); resp.StatusCode != http.StatusSeeOther || len(c) != 1 || c[0].Value != "kk" {
		t.Fatalf("choosing: %d %v", resp.StatusCode, c)
	}
	again := mustLogin(t, srv, "alice", "alice-password-1")
	see(alice, "kk")
	see(again, "kk")
	see(again, "kk", inRussian)
	see(owner, "en")
	if _, body := do(t, "GET", srv.URL+"/api/v1/issues/NO-1", "", withCk(again.cookie)); !strings.Contains(body, "тапсырма") {
		t.Errorf("an error of the API: %s", body)
	}

	do(t, "POST", srv.URL+"/lang", "lang=xx", form, withCk(alice.cookie))
	see(again, "kk")
}
