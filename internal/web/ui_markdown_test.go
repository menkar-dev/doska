//go:build ui

package web

import (
	"fmt"
	"testing"
)

const markedText = `1. Merge the letters

2. Call the owner
   - [x] of *Murka*
     - [ ] before noon
12. Close the day

> Said the owner:
> - one letter

|  |  |
|---|---|
| a | b |`

func TestBrowserMarkdownText(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("md", "Marks")
		tk := u.task("md", "Marked text", map[string]any{"description": markedText})
		u.api("POST", fmt.Sprintf("/api/v1/issues/%d/comments", tk.ID), map[string]any{"text": markedText}, nil)
		u.login()
		for _, w := range []int{1440, 390} {
			for _, dark := range []bool{false, true} {
				u.viewport(w, 900)
				u.dark(dark)
				u.open("/t/" + id(tk.ID))
				for _, box := range []string{".yt-desc.md", ".entry.comment .md"} {
					at := fmt.Sprintf("%s, %d, dark %v", box, w, dark)
					if got := u.jsStr(`[...document.querySelectorAll("` + box + ` input[type=checkbox]")].map((c) => [c.ariaLabel, c.checked, c.disabled].join()).join(" | ")`); got != "Completed,true,true | Not completed,false,true" {
						u.Errorf("%s: checkboxes: %s", at, got)
					}
					// beside the text, inside the box
					if bad := u.jsStr(`(() => { const box = document.querySelector("` + box + `").getBoundingClientRect();
						return [...document.querySelectorAll("` + box + ` .md-task")].filter((li) => { const c = li.querySelector("input").getBoundingClientRect(), r = li.getBoundingClientRect();
							return c.left < box.left || c.right > r.left + 2 || c.top < r.top || c.bottom > r.top + 26; }).map((li) => li.textContent).join(" | "); })()`); bad != "" {
						u.Errorf("%s: the checkbox is out of place: %s", at, bad)
					}
					if u.seen(box+" thead") || !u.seen(box+" td") {
						u.Errorf("%s: the empty header of the table is in sight", at)
					}
				}
				if over := u.jsInt(`document.documentElement.scrollWidth - innerWidth`); over > 0 {
					u.Errorf("%d, dark %v: the page is %d px wider than the window", w, dark, over)
				}
			}
		}
		// A click on a checkbox edits the text, as a click beside it does.
		u.viewport(1440, 900)
		u.click(".yt-desc .md-task > input")
		u.wait("the editor", `document.querySelector(".yt-desc textarea")?.value.startsWith("1. Merge")`)
	})
}
