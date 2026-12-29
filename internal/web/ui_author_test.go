//go:build ui

package web

import "testing"

func TestBrowserReporterEditsOwnIssuesOnly(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		kim := u.person("kim")
		other := u.task("alpha", "Write release notes", nil)
		u.login()
		if got := u.send("POST", "/api/v1/roles", `{"key":"reporter","name":"Reporter"}`); got != "201" {
			u.Fatalf("role: %s", got)
		}
		if got := u.jsStr(`fetch("/api/v1/permission-schemes").then((r) => r.json()).then(({items: [s]}) => {
			for (const p of ["browse", "create", "comment"]) s.grants[p].push("reporter");
			return fetch("/api/v1/permission-schemes/" + s.id, {method: "PATCH", headers: {"Content-Type": "application/json"},
				body: JSON.stringify({grants: s.grants})}).then((r) => String(r.status));
		})`); got != "200" {
			u.Fatalf("scheme: %s", got)
		}
		u.role("alpha", kim.ID, "reporter")

		u.logout()
		u.loginUser("kim", "kim-password-1")
		if got := u.send("POST", "/api/v1/issues", `{"title":"My report","project":"alpha"}`); got != "201" {
			u.Fatalf("create: %s", got)
		}
		u.open("/search?jql=project+%3D+alpha")
		row := func(title string) string {
			return `[...document.querySelectorAll("tr.yt-row")].find((r) => r.textContent.includes(` + jsq(title) + `))`
		}
		picks := func(title string) bool { return u.jsBool(row(title) + `.querySelector(".pick") !== null`) }
		if !picks("My report") || picks("Write release notes") {
			u.Errorf("search: controls on the wrong rows")
		}
		var mine int64
		u.js(`Number(`+row("My report")+`.dataset.id)`, &mine)
		u.openIssue(mine)
		if u.count(`[data-inline="title"]`) == 0 {
			u.Errorf("own issue: no inline title")
		}
		u.openIssue(other.ID)
		if u.count(`[data-inline="title"]`) != 0 {
			u.Errorf("another's issue: inline title")
		}
	})
}
