//go:build ui

package main

import (
	"fmt"
	"strings"
	"testing"
)

// DOSKA-64: размер карточек S/M/L и свёрнутые колонки; всё — в localStorage и
// переживает перезагрузку и автообновление.
func TestBrowserBoardDensityCollapseDOSKA64(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Плотность", laneStatuses, nil)
		u.projectWithWorkflow("den", "Density", wf)
		tk := u.task("den", "A long card title that does not fit into one line of a narrow column, to be clamped by the size", map[string]any{"status": "ready", "estimate": 2})
		u.task("den", "Review card", map[string]any{"status": "review"})
		u.login()
		u.viewport(1440, 900)
		u.open("/?project=den&sprint=")
		u.wait("доска", u.inCol(tk.ID, "ready"))
		clamp := func() string {
			return u.jsStr(fmt.Sprintf(`getComputedStyle(document.querySelector(%s + " .title")).webkitLineClamp`, jsq(cardSel(tk.ID))))
		}
		if clamp() != "2" {
			u.Errorf("M: заголовок в %s строки, ждали 2", clamp())
		}
		u.click(`button[data-size="s"]`)
		u.wait("S", `document.querySelector(".board").classList.contains("s")`)
		if clamp() != "1" || u.jsBool(fmt.Sprintf(`document.querySelector(%s + " .bot").offsetParent !== null`, jsq(cardSel(tk.ID)))) {
			u.Errorf("S: заголовок в %s строку, низ карточки виден", clamp())
		}
		u.click(`button[data-size="l"]`)
		u.wait("L", `document.querySelector(".board").classList.contains("l")`)
		if clamp() != "3" {
			u.Errorf("L: заголовок в %s строки, ждали 3", clamp())
		}
		if v := u.jsStr(`localStorage.getItem("tb.board.size")`); v != "l" || !strings.Contains(u.url(), "size=l") {
			u.Errorf("размер не запомнен: ls %q, адрес %s", v, u.url())
		}
		u.open("/?project=den&sprint=")
		u.wait("размер L после перезагрузки", `document.querySelector(".board").classList.contains("l")`)

		// Нажатие на сам заголовок колонку не сворачивает: сворачивает только кнопка «‹» (владелец 04.12 — Testing
		// с четырьмя карточками свернулась от случайного клика по названию).
		u.clickJS(`.colh[data-col="review"] .colh-t`)
		var title bool
		u.js(`document.querySelector('.colh[data-col="review"]').classList.contains("collapsed")`, &title)
		if title {
			u.Errorf("клик по названию свернул колонку")
		}
		// Свёрнутая колонка: узкая полоса с вертикальной подписью и числом.
		u.clickJS(`.colh[data-col="review"] .cc`)
		u.wait("колонка свёрнута", `document.querySelector('.colh[data-col="review"]').classList.contains("collapsed")`)
		var m struct {
			W      float64
			Mode   string
			Vt     string
			Hidden bool
		}
		u.js(`(() => { const h = document.querySelector('.colh[data-col="review"]'), v = h.querySelector(".vt");
  return {W: h.getBoundingClientRect().width, Mode: getComputedStyle(v).writingMode, Vt: v.textContent.trim(), Hidden: document.querySelector('.col[data-col="review"] .card').offsetParent === null}; })()`, &m)
		if m.W > 40 || !strings.HasPrefix(m.Mode, "vertical") || m.Vt != "Code Review · 1" || !m.Hidden {
			u.Errorf("свёрнутая колонка: ширина %v, writing-mode %q, подпись %q, карточки скрыты: %v", m.W, m.Mode, m.Vt, m.Hidden)
		}
		// Переживает автообновление и перезагрузку.
		u.refreshMark()
		u.waitRefreshed("свёрнутая колонка")
		if !u.jsBool(`document.querySelector('.colh[data-col="review"]').classList.contains("collapsed")`) {
			u.Errorf("автообновление развернуло колонку")
		}
		u.open("/?project=den&sprint=")
		u.wait("свёрнута после перезагрузки", `document.querySelector('.colh[data-col="review"]').classList.contains("collapsed")`)
		u.clickJS(`.colh[data-col="review"] .vt`)
		u.wait("развёрнута", `!document.querySelector('.colh[data-col="review"]').classList.contains("collapsed")`)
	})
}
