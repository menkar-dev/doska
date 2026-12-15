//go:build ui

package web

import (
	"testing"
	"time"
)

// Зонд DOSKA-251: waitToast опрашивает текущее #toast.show, а say() в app.js гасит тост
// через 2500 мс. Если между действием и опросом проходит больше этого, тост уже погас
// и ожидание падает тем же текстом, что и в нагруженных прогонах.
// Тест нарочно красный — доказательство причины, а не защита от регресса.

const toastJournal = `(() => { const t = document.getElementById("toast"); window.__toasts = [];
  new MutationObserver(() => window.__toasts.push([Math.round(performance.now()), t.className, t.textContent])).observe(t, {attributes: true, childList: true, characterData: true, subtree: true}); })()`

func TestProbeToastGoneBeforePollDOSKA251(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "Старое имя", map[string]any{"priority": "P2"})
		u.login()
		u.open("/browse/" + id(tk.ID))
		u.js(toastJournal, nil)

		save := func(name string) {
			u.click("h1.yt-summary")
			u.wait("заголовок в правке", `document.querySelector("[data-inline-input=title]")`)
			u.js(`document.querySelector("[data-inline-input=title]").select()`, nil)
			u.typeText(name)
			u.key("Enter")
		}
		// Контроль: без задержки опрос тост ловит.
		save("Имя один")
		u.waitToast("Summary saved", false)
		u.wait("тост погас сам", `!document.getElementById("toast").classList.contains("show")`)

		// Опыт: тот же шаг, но опрос начинается позже 2500 мс.
		save("Имя два")
		time.Sleep(3 * time.Second)
		defer func() {
			u.Logf("журнал тоста (мс от загрузки, класс, текст): %s", u.jsStr(`JSON.stringify(window.__toasts)`))
		}()
		u.waitToast("Summary saved", false)
	})
}
