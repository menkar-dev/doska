//go:build ui

package web

import "testing"

func TestBrowserReporterEditsOwnIssuesOnly(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		kim := u.person("kim")
		other := u.task("alpha", "Write release notes", nil)
		u.login()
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
