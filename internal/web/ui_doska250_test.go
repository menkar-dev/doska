//go:build ui

package web

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// DOSKA-250: на доске с дорожками по эпикам свёрнутая колонка (вертикальная подпись .vt,
// выходящая из шапки вниз) не должна ложиться на строки заголовков дорожек.
// Подпись — absolute в sticky-шапке (z-index 3), заголовок дорожки лежит ниже (z-index 1) и
// растянут на всю ширину сетки, значит проходит под свёрнутой колонкой.
func TestBrowserBoardCollapsedColsOverLanesDOSKA250(t *testing.T) {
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
		// Пересечение прямоугольников: подпись/шапка свёрнутой колонки с текстом (b, мета, счётчик) заголовка дорожки.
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
				u.wait("колонки свёрнуты", `document.querySelectorAll(".colh.collapsed").length === 3`)
				shot(fmt.Sprintf("250-%s-%s", theme, size))
				if hits := u.jsStr(probe); hits != "[]" {
					u.Errorf("%s/%s: свёрнутые колонки перекрывают текст заголовков дорожек: %s", theme, size, hits)
				}
			}
		}
	})
}
