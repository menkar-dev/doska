//go:build ui

package web

import (
	"strings"
	"testing"
)

func TestBrowserHistoryLineStaysBesideTheAvatar(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("hi", "History")
		tk := u.task("hi", "Short", nil)
		u.patch(tk.ID, map[string]any{"title": strings.Repeat("A long title of an issue that fills the line. ", 4)})
		u.login()
		for _, w := range []int{1440, 390} {
			u.viewport(w, 900)
			u.open("/t/" + id(tk.ID))
			u.wait("history", `document.querySelectorAll(".yt-hist").length`)
			if got := u.jsStr(`[...document.querySelectorAll(".yt-hist")].filter((r) => {
  const a = r.querySelector(".yt-ava").getBoundingClientRect(), b = r.querySelector(".yt-evb").getBoundingClientRect();
  return b.left < a.right || b.top >= a.bottom || document.documentElement.scrollWidth > innerWidth;
}).map((r) => r.textContent.trim().slice(0, 60)).join(" | ")`); got != "" {
				u.Errorf("%d px: the line is under the avatar: %s", w, got)
			}
		}
	})
}
