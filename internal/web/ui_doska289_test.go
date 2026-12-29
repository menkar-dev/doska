//go:build ui

package web

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// DOSKA289_SHOTS=<dir> also takes the screenshots.
func TestBrowserReadyMatrixDOSKA289(t *testing.T) {
	dir := os.Getenv("DOSKA289_SHOTS")
	if dir != "" {
		os.MkdirAll(dir, 0o755)
	}
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		olga, kim, vera := u.person("olga"), u.person("kim"), u.person("vera")
		mine := u.task("alpha", "Check the export", map[string]any{"assignee": "kim"})
		other := u.task("alpha", "Write release notes", map[string]any{"assignee": "olga"})
		u.role("alpha", olga.ID, "administrator")
		u.role("alpha", kim.ID, "developer")
		u.login()
		if got := u.send("POST", "/api/v1/users", `{"kind":"agent","name":"bot-docs"}`); got != "201" {
			u.Fatalf("agent: %s", got)
		}
		u.send("POST", "/api/v1/permission-schemes", `{"name":"Readers","grants":{"browse":["administrator","developer","viewer"]}}`)

		shot := func(name string) {
			if dir == "" {
				return
			}
			for _, w := range []int{1280, 390} {
				for _, dark := range []bool{false, true} {
					u.dark(dark)
					theme := map[bool]string{false: "light", true: "dark"}[dark]
					u.shot(filepath.Join(dir, fmt.Sprintf("%s-%d-%s.png", name, w, theme)), w)
				}
			}
			u.dark(false)
			u.viewport(1280, 900)
		}
		u.viewport(1280, 900)
		u.open("/settings/permissions")
		u.js(`document.querySelectorAll("#schemes details").forEach((d) => d.open = true)`, nil)
		shot("schemes")

		u.open("/settings/projects/alpha")
		row := `#people tr[data-label="kim"] [data-member-role]`
		u.setValue(row, "contributor")
		u.wait("preview", `document.querySelector("#dlg-rights").open`)
		want := func(part string) {
			if !u.jsBool(`document.querySelector("#dlg-rights").textContent.includes(` + jsq(part) + `)`) {
				u.Errorf("preview lacks %q: %s", part, u.jsStr(`document.querySelector("#dlg-rights").textContent`))
			}
		}
		want("kim")
		want("Loses: ")
		want("Gains on issues assigned to them only: ")
		shot("preview-role")
		u.click(`#dlg-rights [data-dialog-close]`)
		u.wait("closed", `!document.querySelector("#dlg-rights").open`)
		u.wait("role back", `document.querySelector(`+jsq(row)+`)?.value === "developer"`)

		u.setValue(row, "contributor")
		u.confirmRights()
		u.waitToast("Members saved", false)
		u.wait("saved", `document.querySelector(`+jsq(row)+`)?.value === "contributor"`)

		readers := u.jsStr(`fetch("/api/v1/permission-schemes").then((r) => r.json()).then((d) => String(d.items.find((s) => s.name === "Readers").id))`)
		u.setValue(`[data-project-scheme]`, readers)
		u.wait("preview", `document.querySelector("#dlg-rights").open`)
		want("olga")
		shot("preview-scheme")
		u.click(`#dlg-rights [data-dialog-close]`)
		u.wait("closed", `!document.querySelector("#dlg-rights").open`)
		u.wait("scheme back", `document.querySelector("[data-project-scheme]").value === "0"`)

		u.clickUntil("[data-new=project]", "new project", `document.querySelector("#dlg-project").open`)
		u.wait("owners", `[...document.querySelector("#dlg-project [name=owner]").options].some((o) => o.value === "olga")`)
		shot("new-project")
		u.fill("#dlg-project input[name=name]", "Gamma")
		u.setValue("#dlg-project [name=owner]", "vera")
		u.click("#dlg-project button.primary")
		u.wait("owner saved", fmt.Sprintf(`fetch("/api/v1/projects/gamma/access").then((r) => r.ok ? r.json() : {members: []}).then((d) => d.members.some((m) => m.subject === "%d" && m.role === "administrator"))`, vera.ID))

		// the contributor's pages: own issue editable, another's not, watching offered
		as := func(name string) {
			if err := u.p.call(u.ctx, "Network.clearBrowserCookies", nil, nil); err != nil {
				u.Fatalf("cookies: %v", err)
			}
			u.loginUser(name, name+"-password-1")
		}
		editable := `!!document.querySelector('.yt-fields .fr[data-field=status] select, .yt-fields .fr[data-field=status] button')`
		as("kim")
		u.openIssue(mine.ID)
		if !u.jsBool(editable) {
			u.Errorf("contributor cannot move his own issue")
		}
		shot("contributor-own")
		u.openIssue(other.ID)
		if u.jsBool(editable) {
			u.Errorf("contributor is offered another's state")
		}
		as("vera")
		u.st.SetMember(t.Context(), "alpha", vera.ID, "viewer")
		u.openIssue(mine.ID)
		if u.jsBool(editable) {
			u.Errorf("viewer is offered the state")
		}
		u.click(`button.yt-btn[data-watch]`)
		u.waitToast("watching", false)
	})
}
