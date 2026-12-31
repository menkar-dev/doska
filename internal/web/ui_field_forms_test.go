//go:build ui

package web

import (
	"fmt"
	"testing"
)

// every window of the field panel shows its form whole
func TestBrowserIssueFieldWindowsFit(t *testing.T) {
	uiTest(t, func(u *U) {
		f := u.seedIssue()
		u.login()
		for _, lang := range []string{"en", "ru"} {
			for _, w := range []int{1440, 1100, 1000, 390} {
				u.lang(lang)
				u.viewport(w, 900)
				u.open(fmt.Sprintf("/browse/%d", f.Task.ID))
				u.wait("the panel", `document.querySelector(".yt-fields .fr[data-field=spent][tabindex]")`)
				var bad []string
				u.js(`(() => {
					const bad = [], seen = [], more = document.querySelector(".yt-fields:not(.all) > .yt-more");
					if (more && more.offsetParent) (more.querySelector("button") || more).click();
					for (const field of [...document.querySelectorAll(".yt-fields .fr[aria-haspopup]")].map((r) => r.dataset.field)) {
						const row = document.querySelector('.yt-fields .fr[data-field="' + field + '"]');
						if (!row || !row.offsetParent) continue;
						row.click();
						const pop = row.querySelector(".yt-pop");
						if (!pop) continue;
						seen.push(field);
						if (pop.scrollWidth > pop.clientWidth) bad.push(field + ": " + pop.scrollWidth + " in " + pop.clientWidth);
						const edge = pop.getBoundingClientRect();
						if (edge.left < 0 || edge.right > innerWidth) bad.push(field + ": outside the window");
						const day = pop.querySelector("input[type=date]");
						if (day && day.offsetWidth < 125) bad.push(field + ": the date has " + day.offsetWidth);
						row.click();
					}
					for (const must of ["status", "spent", "due", "sprint"]) if (!seen.includes(must)) bad.push(must + ": did not open");
					return bad;
				})()`, &bad)
				if len(bad) > 0 {
					u.Errorf("%s, %d px: %q", lang, w, bad)
				}
			}
		}
		u.lang("en")
		u.viewport(1440, 900)
	})
}
