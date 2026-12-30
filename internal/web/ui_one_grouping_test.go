//go:build ui

package web

import (
	"net/url"
	"path/filepath"
	"strconv"
	"testing"
)

// One switch and one fold button on every screen with groups; each screen remembers its own choice.
func TestBrowserGroupingIsTheSameEverywhere(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("grp", "Groups")
		u.sprint("grp", "Sprint 1", nil)
		epic := u.task("grp", "The epic", map[string]any{"type": "epic"})
		u.task("grp", "In the backlog", map[string]any{"parent": epic.ID})
		u.task("grp", "In the sprint", map[string]any{"parent": epic.ID, "sprint": "Sprint 1", "status": "ready"})
		u.task("grp", "Alone", map[string]any{"sprint": "Sprint 1", "status": "ready"})
		u.login()
		u.viewport(1280, 800)
		for _, path := range []string{"/?project=grp&sprint=", "/backlog?project=grp", "/search?jql=" + url.QueryEscape("project = grp"), "/sprints?project=grp", "/sprints/plan?project=grp"} {
			u.open(path)
			if n := u.count("[data-group]"); n != 0 {
				u.Errorf("%s: %d groups before any choice", path, n)
			}
			if !u.jsBool(`(() => { const s = document.querySelectorAll("[data-group-current]"); return s.length === 1 && s[0].checkVisibility() && !s[0].closest("details") && s[0].getBoundingClientRect().top < 260; })()`) {
				u.Errorf("%s: the switch is not in sight at the top: %s", path, u.jsStr(`document.title + " " + document.body.innerText.slice(0, 300)`))
			}
			u.nav(func() { u.click(`a[data-group-mode="epic"]`) })
			u.open(path)
			u.wait(path+": the choice is remembered", `document.querySelectorAll("[data-group]").length > 0 && document.querySelector("[data-group-current]").dataset.groupCurrent === "epic"`)
			all := `[...document.querySelectorAll("[data-group]")]`
			u.click("[data-group-fold]")
			u.wait(path+": all folded", all+`.every((g) => g.classList.contains("collapsed")) && document.querySelector("[data-fold-label]").textContent === "Expand all"`)
			if path[:2] == "/?" && u.jsBool(`[...document.querySelectorAll(".board .card")].some((c) => c.checkVisibility())`) {
				u.Errorf("a folded lane shows its cards")
			}
			u.open(path)
			u.wait(path+": still folded", all+`.every((g) => g.classList.contains("collapsed"))`)
			u.js(`document.body.dispatchEvent(new KeyboardEvent("keydown", { code: "KeyZ", key: "z", bubbles: true }))`, nil)
			u.wait(path+": all open", `!`+all+`.some((g) => g.classList.contains("collapsed"))`)
			u.nav(func() { u.click(`a[data-group-mode="none"]`) })
		}
	})
}

// The fold button and the count of folded groups come and go; the modes must not move under the cursor.
func TestBrowserGroupingModesStayInPlace(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("grp", "Groups")
		u.sprint("grp", "Sprint 1", nil)
		for i := range 2 {
			epic := u.task("grp", "The epic "+strconv.Itoa(i), map[string]any{"type": "epic"})
			for j := range 12 {
				more := map[string]any{"parent": epic.ID}
				if j%2 == 0 {
					more["sprint"], more["status"] = "Sprint 1", "ready"
				}
				u.task("grp", "Issue "+strconv.Itoa(j), more)
			}
		}
		u.login()
		where := func() string {
			return u.jsStr(`[...document.querySelectorAll("a[data-group-mode]")].map((a) => { const r = a.getBoundingClientRect(); return [r.left, r.top + scrollY, r.width].map(Math.round).join(","); }).join(" ")`)
		}
		for _, w := range []int{1440, 1280, 390} {
			u.viewport(w, 800)
			for _, path := range []string{"/?project=grp&sprint=", "/backlog?project=grp", "/search?jql=" + url.QueryEscape("project = grp"), "/sprints?project=grp", "/sprints/plan?project=grp"} {
				u.open(path)
				want := where()
				same := func(when string) {
					if got := where(); got != want {
						t.Log(u.jsStr(`JSON.stringify([scrollY, ...[document.querySelector(".grp-tools").parentElement, ...document.querySelector(".grp-tools").parentElement.children, ...document.querySelector(".grp-tools").children].map((e) => { const r = e.getBoundingClientRect(); return e.className + ":" + r.top + "+" + r.height; })])`))
						u.Errorf("%d %s, %s: %s, was %s", w, path, when, got, want)
					}
				}
				u.nav(func() { u.click(`a[data-group-mode="epic"]`) })
				same("by epic")
				if dir := shotDir(); dir != "" {
					u.shot(filepath.Join(dir, "steady-"+strconv.Itoa(w)+"-"+u.jsStr(`document.querySelector("[data-groups]").dataset.groups`)+".png"), w)
				}
				u.click("[data-group-toggle]")
				same("one group folded")
				u.click("[data-group-fold]")
				same("all folded")
				u.click("[data-group-fold]")
				u.nav(func() { u.click(`a[data-group-mode="none"]`) })
				same("back")
			}
		}
	})
}
