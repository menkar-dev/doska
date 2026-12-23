//go:build ui

package web

import (
	"fmt"
	"strings"
	"testing"
)

// Номер задачи и номер блокера на карточке видны целиком при любой ширине колонки.
func TestBrowserCardKeysNotCutDOSKA279(t *testing.T) {
	uiTest(t, func(u *U) {
		u.api("POST", "/api/projects", map[string]any{"key": "mk", "name": "Marker", "prefix": "MARKER"}, nil)
		sp := u.sprint("", "Sprint M", nil)
		u.startSprint(sp.ID)
		b := u.task("mk", "Idempotent payment webhook with a long title", nil)
		held := u.task("mk", "Held card", map[string]any{"sprint": id(sp.ID), "blocked_by": []int64{b.ID}, "priority": 1})
		u.login()
		u.viewport(1440, 900)
		u.open("/?project=mk")
		sel := cardSel(held.ID)
		u.wait("карточка", `!!document.querySelector(`+jsq(sel+" .blk-key")+`)`)
		for _, w := range []int{240, 170, 130} {
			for _, part := range []string{".blk-key", ".card-head .tid"} {
				cut := u.jsStr(fmt.Sprintf(`(() => { const c = document.querySelector(%s); c.style.width = "%dpx";
  const e = c.querySelector(%s), r = document.createRange(); r.selectNodeContents(e); const t = r.getBoundingClientRect();
  for (let p = e; p && p !== c.parentElement; p = p.parentElement) { const b = p.getBoundingClientRect();
    if (getComputedStyle(p).display !== "inline" && (t.right > b.right + 1 || t.bottom > b.bottom + 1)) return p.className + " " + Math.round(t.right - b.right) + "/" + Math.round(t.bottom - b.bottom); }
  return ""; })()`, jsq(sel), w, jsq(part)))
				if cut != "" {
					u.Errorf("ширина %d: %s обрезан: %s", w, part, cut)
				}
			}
		}
		if got := u.text(sel + " .blk"); !strings.HasPrefix(got, "Blocked by "+b.Handle()) {
			u.Errorf("маркер: %q", got)
		}
	})
}
