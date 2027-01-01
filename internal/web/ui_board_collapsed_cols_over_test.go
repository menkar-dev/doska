//go:build ui

package web

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// The label is absolute in the sticky header (z-index 3); the lane title below (z-index 1), stretched across the
// grid, passes under the collapsed column.
func TestBrowserBoardCollapsedColsOverLanes(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Дорожки250", laneStatuses, nil)
		u.projectWithWorkflow("l250", "Lanes250", wf)
		e1 := u.task("l250", "First epic with a fairly long title", map[string]any{"type": "epic"})
		e2 := u.task("l250", "Second epic", map[string]any{"type": "epic"})
		for i := 0; i < 2; i++ {
			u.task("l250", fmt.Sprintf("Card A%d", i), map[string]any{"parent": e1.ID, "status": "ready", "estimate": 2})
			u.task("l250", fmt.Sprintf("Card B%d", i), map[string]any{"parent": e2.ID, "status": "doing", "estimate": 3})
		}
		u.task("l250", "Reviewed", map[string]any{"parent": e2.ID, "status": "review", "estimate": 1})
		u.login()
		u.viewport(1920, 900)

		shot := func(name string) {
			if d := os.Getenv("QA_SHOTS"); d != "" {
				os.MkdirAll(d, 0o755)
				u.shot(filepath.Join(d, name+".png"), 1920)
			}
		}
		const probe = `(() => { const hit = [];
  const r = (e) => e.getBoundingClientRect();
  const x = (a, b) => a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;
  const texts = [...document.querySelectorAll('.yt-lane > b, .yt-lane > .meta-l, .yt-lane > .tid, .yt-lane > .bar-mini')];
  for (const c of document.querySelectorAll('.colh.collapsed')) {
    for (const part of [c.querySelector('.vt'), c]) {
      const pr = r(part);
      for (const t of texts) { if (t.offsetParent !== null && x(pr, r(t))) hit.push(c.dataset.col + ' ' + part.className + ' x ' + t.textContent.trim().slice(0, 30)); }
    }
  }
  return JSON.stringify(hit); })()`
		for _, theme := range []string{"light", "dark"} {
			u.p.call(u.ctx, "Emulation.setEmulatedMedia", map[string]any{
				"features": []map[string]any{{"name": "prefers-color-scheme", "value": theme}}}, nil)
			for _, size := range []string{"s", "m", "l"} {
				u.open("/?project=l250&sprint=&lanes=epic&size=" + size)
				u.wait("дорожки", `document.querySelectorAll(".yt-lane").length >= 2`)
				u.js(`localStorage.setItem("tb.board.cols", JSON.stringify(["ready","doing","review"]))`, nil)
				u.open("/?project=l250&sprint=&lanes=epic&size=" + size)
				u.wait("колонки свёрнуты", `document.querySelectorAll(".colh.collapsed[data-col=ready], .colh.collapsed[data-col=doing], .colh.collapsed[data-col=review]").length === 3`)
				shot(fmt.Sprintf("250-%s-%s", theme, size))
				if hits := u.jsStr(probe); hits != "[]" {
					u.Errorf("%s/%s: свёрнутые колонки перекрывают текст заголовков дорожек: %s", theme, size, hits)
				}
				if tight := u.jsStr(`[...document.querySelectorAll('.colh.collapsed')].filter((h) => { const v = h.querySelector('.vt').getBoundingClientRect(), r = h.getBoundingClientRect(); return v.top - r.top < 12 || r.bottom - v.bottom < 11; }).map((h) => h.dataset.col).join()`); tight != "" {
					u.Errorf("%s/%s: подпись впритык к краю заголовка: %s", theme, size, tight)
				}
				const shown = `[...document.querySelectorAll('.col.collapsed .card')].filter((c) => c.offsetParent !== null).length`
				var n int
				if u.js(shown, &n); n != 0 {
					u.Errorf("%s/%s: в свёрнутых колонках видно карточек: %d", theme, size, n)
				}
				u.open("/?project=l250&sprint=&lanes=none&size=" + size)
				u.wait("без дорожек", `document.querySelectorAll(".col.collapsed .card").length === 5`)
				shot(fmt.Sprintf("408-%s-%s", theme, size))
				if on := u.jsStr(`[...document.querySelectorAll('.colh.collapsed')].filter((h) => h.querySelector('.vt').getBoundingClientRect().top < h.getBoundingClientRect().bottom).map((h) => h.dataset.col).join()`); on != "" {
					u.Errorf("%s/%s: подпись лежит на цветном заголовке: %s", theme, size, on)
				}
				if u.js(shown, &n); n != 0 {
					u.Errorf("%s/%s без дорожек: в свёрнутых колонках видно карточек: %d", theme, size, n)
				}
			}
		}
	})
}
