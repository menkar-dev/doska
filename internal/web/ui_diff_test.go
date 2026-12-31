//go:build ui

package web

import (
	"fmt"
	"testing"
)

func TestBrowserDiffOpensForDescriptionAndComment(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("df", "Diff")
		tk := u.task("df", "Gate", map[string]any{"description": "Open the gate\nat nine"})
		u.patch(tk.ID, map[string]any{"description": "Open the gate\nat ten"})
		var c struct{ ID int64 }
		u.api("POST", fmt.Sprintf("/api/tasks/%d/comments", tk.ID), map[string]any{"text": "Ready on Monday"}, &c)
		u.api("PATCH", fmt.Sprintf("/api/v1/comments/%d", c.ID), map[string]any{"text": "Ready on Friday"}, nil)
		u.login()
		u.viewport(390, 844)
		u.open("/t/" + id(tk.ID))
		u.click(".yt-changes details.diff > summary")
		u.wait("the diff of the description", `document.querySelector(".yt-changes .dl.add mark")?.textContent === "ten"`)
		u.click(".yt-changes details.was-text > summary")
		u.wait("the earlier text in full", `document.querySelector(".yt-changes .was-text pre").offsetHeight > 0`)
		u.click("details.history > summary")
		u.click("details.history details.diff > summary")
		u.wait("the diff of the comment", `document.querySelector("details.history .dl.del mark")?.textContent === "Monday"`)
		if got := u.jsInt(`document.documentElement.scrollWidth - innerWidth`); got > 0 {
			u.Errorf("the page scrolls sideways by %d px", got)
		}
		// a change from elsewhere redraws the page; the open diffs stay
		u.patch(tk.ID, map[string]any{"title": "Gate again"})
		u.wait("redrawn", `document.querySelector("article.yt-issue").textContent.includes("Gate again")`)
		u.wait("still open", `document.querySelector(".yt-changes .dl.add mark") && document.querySelector("details.history .dl.del mark")`)
	})
}
