package web

import (
	"net/url"
	"strings"
	"testing"
)

func TestSecondStepIsHiddenUntilAllowed(t *testing.T) {
	e := newSecondEnv(t, testSecretKey)
	e.svc.SecondStep().Allow(false)
	owner := e.signIn(t, "owner", "owner-password-1")
	for _, path := range []string{"/account", "/settings/users"} {
		if p := e.browse(t, path, nil, owner); p.code != 200 || strings.Contains(p.body, "second-step") {
			t.Fatalf("%s: %d, the second step is mentioned", path, p.code)
		}
	}
	if p := e.browse(t, "/account/second-step", nil, owner); p.code != 404 {
		t.Fatalf("the page: %d", p.code)
	}
	for path, form := range map[string]url.Values{
		"/account/second-step/start":   {"password": {"owner-password-1"}},
		"/account/second-step/confirm": {"code": {"123456"}},
		"/settings/users/second-step":  {"required": {"true"}},
	} {
		if p := e.browse(t, path, form, owner); p.code != 404 {
			t.Fatalf("%s: %d", path, p.code)
		}
	}
	if !e.opens(t, owner) {
		t.Fatal("a refused requirement must lock nobody out")
	}
}

func TestSecondStepSurvivesTheSwitch(t *testing.T) {
	e := newSecondEnv(t, testSecretKey)
	e.account(t, "anna", "admin")
	owner := e.signIn(t, "owner", "owner-password-1")
	d, _ := e.enroll(t, owner, "owner-password-1")
	if p := e.browse(t, "/settings/users/second-step", url.Values{"required": {"true"}}, owner); p.code != 303 {
		t.Fatalf("require: %d", p.code)
	}
	e.svc.SecondStep().Allow(false)

	if anna := e.signIn(t, "anna", "anna-password-1"); !e.opens(t, anna) {
		t.Fatal("nobody can turn it on now, so nobody may be held at that page")
	}
	step := e.pending(t, "owner", "owner-password-1")
	if p := e.code(t, step, d.wrong()); p.code != 401 {
		t.Fatalf("who has it is still asked for a code: %d", p.code)
	}
	if p := e.browse(t, "/account", nil, owner); !strings.Contains(p.body, "/account/second-step") {
		t.Fatal("who has it must be able to turn it off")
	}
	p := e.browse(t, "/account/second-step/off", url.Values{"password": {"owner-password-1"}, "code": {d.next()}}, owner)
	if p.code != 303 || p.header.Get("Location") != "/account" {
		t.Fatalf("off: %d %s", p.code, p.header.Get("Location"))
	}
	if !e.opens(t, e.signIn(t, "owner", "owner-password-1")) {
		t.Fatal("the password alone is enough again")
	}
}
