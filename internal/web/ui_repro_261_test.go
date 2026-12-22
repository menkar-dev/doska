//go:build ui

package web

import (
	"os"
	"testing"
)

// holdRefresh придерживает ответы перечитывания страницы (fetch с cache: "no-store"), пока тест не вызовет
// __release(): гонка «человек открыл выбор, пока ответ в пути» без пауз по времени.
const holdRefresh = `(() => { const f = window.fetch.bind(window); window.__held = []; window.__hold = false; window.__swaps = 0;
  window.__release = () => { window.__hold = false; window.__held.splice(0).forEach((ok) => ok()); };
  window.fetch = async (url, o) => { const r = await f(url, o);
    if (window.__hold && o && o.cache === "no-store") await new Promise((ok) => window.__held.push(ok));
    return r; };
  document.addEventListener("DOMContentLoaded", () => { const m = document.getElementById("main");
    if (m) new MutationObserver((l) => { if (l.some((x) => x.target === m)) window.__swaps++; }).observe(m, { childList: true }); });
})();`

// DOSKA-261: подмена #main по ответу, запрошенному до открытия выбора, стирает открытый выбор и набранное в нём.
func TestBrowserRefreshKeepsOpenPickerDOSKA261(t *testing.T) {
	if os.Getenv("DOSKA_REPRO") == "" {
		t.Skip("DOSKA-261 не исправлена; воспроизвести: DOSKA_REPRO=1")
	}
	open := func(u *U, extra map[string]any) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "Задача", extra)
		u.login()
		u.slowRefresh()
		if err := u.p.call(u.ctx, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": holdRefresh}, nil); err != nil {
			u.Fatalf("придержать ответ: %v", err)
		}
		u.open("/browse/" + id(tk.ID))
	}
	row := func(f string) string { return ".fr[data-field=" + f + "]" }
	has := func(sel string) string { return "!!document.querySelector(" + jsq(sel) + ")" }
	released := func(u *U) {
		u.js(`window.__swaps = 0; window.__release()`, nil)
		u.wait("страница перечитана", `window.__swaps > 0`)
	}
	check := func(u *U, what, expr string) {
		var ok bool
		u.js(expr, &ok)
		if !ok {
			u.Errorf("после перечитывания: %s", what)
		}
	}

	// Путь BOARD16: сохранил поле, тост уже есть, перечитывание в пути, открыл следующее поле.
	t.Run("после своего сохранения", func(t *testing.T) {
		uiTest(t, func(u *U) {
			open(u, nil)
			u.js(`window.__hold = true`, nil)
			u.click(row("priority"))
			u.click(row("priority") + ` .yt-pop .opt[data-value="P0"]`)
			u.waitToast("Priority: P0", false)
			u.wait("ответ придержан", `window.__held.length === 1`)
			u.click(row("estimate"))
			u.wait("выбор открыт", has(row("estimate")+" .yt-pop"))
			released(u)
			check(u, "список оценки закрылся сам", has(row("estimate")+" .yt-pop"))
		})
	})
	// Тик автообновления: в момент запроса ничего не открыто, typing() проверен только до него.
	t.Run("тик автообновления", func(t *testing.T) {
		uiTest(t, func(u *U) {
			open(u, nil)
			u.js(`window.__hold = true; void TB.refresh()`, nil)
			u.wait("ответ придержан", `window.__held.length === 1`)
			u.click(row("assignee"))
			u.wait("выбор открыт", has(row("assignee")+" .yt-pop .q"))
			u.fill(row("assignee")+" .yt-pop .q", "cla")
			released(u)
			check(u, "выбор исполнителя закрылся, набранное пропало",
				`(document.querySelector(`+jsq(row("assignee")+" .yt-pop .q")+`) || {}).value === "cla"`)
		})
	})
	t.Run("набранное в поле даты", func(t *testing.T) {
		uiTest(t, func(u *U) {
			open(u, nil)
			u.js(`window.__hold = true; void TB.refresh()`, nil)
			u.wait("ответ придержан", `window.__held.length === 1`)
			u.click(row("due"))
			u.wait("поле открыто", has(row("due")+" .yt-pop input"))
			u.setValue(row("due")+" .yt-pop input", "2027-01-15")
			released(u)
			check(u, "поле срока закрылось, дата пропала",
				`(document.querySelector(`+jsq(row("due")+" .yt-pop input")+`) || {}).value === "2027-01-15"`)
			// Стёртое поле остаётся в переменной pop: щелчок мимо сохраняет то, чего на экране уже нет.
			u.click(".yt-desc")
			u.wait("щелчок дошёл", `document.querySelector("textarea[data-inline-input=description]") || window.__toasts.length > 0`)
			u.Logf("после щелчка мимо: тосты %v", u.jsStr(`JSON.stringify(window.__toasts.map((x) => x.text))`))
		})
	})
	// Контроль: правка заголовка на месте переживает ту же подмену (hooks в issue.js).
	t.Run("контроль: правка заголовка", func(t *testing.T) {
		uiTest(t, func(u *U) {
			open(u, nil)
			u.js(`window.__hold = true; void TB.refresh()`, nil)
			u.wait("ответ придержан", `window.__held.length === 1`)
			u.click("h1.yt-summary")
			u.wait("правка открыта", has("[data-inline-input=title]"))
			u.setValue("[data-inline-input=title]", "Набрано")
			released(u)
			check(u, "правка заголовка пропала", `(document.querySelector("[data-inline-input=title]") || {}).value === "Набрано"`)
		})
	})
}
