//go:build ui

package web

import (
	"testing"
	"time"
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

// Ответ перечитывания, запрошенный до открытия выбора, не закрывает выбор и не стирает набранное.
func TestBrowserRefreshKeepsOpenPickerDOSKA261(t *testing.T) {
	openEvery := func(u *U, ms int) int64 {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "Задача", nil)
		u.login()
		u.refreshEvery(ms)
		if err := u.p.call(u.ctx, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": holdRefresh}, nil); err != nil {
			u.Fatalf("придержать ответ: %v", err)
		}
		u.open("/browse/" + id(tk.ID))
		return tk.ID
	}
	open := func(u *U) int64 { return openEvery(u, 15000) }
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
			open(u)
			u.js(`window.__hold = true`, nil)
			u.click(row("priority"))
			u.click(row("priority") + ` .yt-pop .opt[data-value="P0"]`)
			u.waitToast("Priority: P0", false)
			u.wait("ответ придержан", `window.__held.length === 1`)
			u.click(row("estimate"))
			u.wait("выбор открыт", has(row("estimate")+" .yt-pop"))
			released(u)
			check(u, "список оценки закрылся сам", has(row("estimate")+" .yt-pop"))
			check(u, "свой приоритет не виден сразу", `document.querySelector(".fr[data-field=priority] .prio").textContent.trim() === "P0"`)
			check(u, "фокус ушёл из выбора", `!!document.activeElement.closest(".fr[data-field=estimate]")`)
			u.click(row("estimate") + ` .yt-pop .opt[data-value="5"]`)
			u.waitToast("Estimation: ", false)
		})
	})
	// Тик автообновления: в момент запроса ничего не открыто, typing() проверен только до него.
	t.Run("тик автообновления", func(t *testing.T) {
		uiTest(t, func(u *U) {
			open(u)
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
			open(u)
			u.js(`window.__hold = true; void TB.refresh()`, nil)
			u.wait("ответ придержан", `window.__held.length === 1`)
			u.click(row("due"))
			u.wait("поле открыто", has(row("due")+" .yt-pop input"))
			u.setValue(row("due")+" .yt-pop input", "2027-01-15")
			released(u)
			check(u, "поле срока закрылось, дата пропала",
				`(document.querySelector(`+jsq(row("due")+" .yt-pop input")+`) || {}).value === "2027-01-15"`)
			// Щелчок мимо сохраняет ровно то, что на экране.
			u.click(".yt-desc")
			u.waitToast("Due date: 2027-01-15", false)
		})
	})
	t.Run("поля больше нет", func(t *testing.T) {
		uiTest(t, func(u *U) {
			tk := open(u)
			u.click(row("due"))
			u.wait("поле открыто", has(row("due")+" .yt-pop input"))
			u.setValue(row("due")+" .yt-pop input", "2027-01-15")
			u.js(`(() => { const f = window.fetch; window.fetch = async (url, o) => { const r = await f(url, o);
  return o && o.cache === "no-store" ? new Response((await r.text()).replace('data-field="due"', 'data-field="gone"')) : r; }; void TB.refresh(); })()`, nil)
			u.wait("страница перечитана", "!"+has(row("due")))
			u.click("footer.foot")
			u.never("сохранено то, чего нет на экране", `window.__toasts.length > 0`, 700*time.Millisecond)
			if d := u.get(tk).Due; d != "" {
				u.Errorf("срок сохранён: %v", d)
			}
		})
	})
	// Тик ушёл до открытия выбора: ответ отброшен, чужая правка приходит после закрытия.
	t.Run("тик ждёт и догоняет", func(t *testing.T) {
		uiTest(t, func(u *U) {
			tk := openEvery(u, 10000)
			u.js(`window.__hold = true`, nil)
			u.waitFor("тик придержан", `window.__held.length > 0`, 15*time.Second)
			u.click(row("tags"))
			u.fill(row("tags")+" .yt-pop .q", "abc")
			u.patch(tk, map[string]any{"priority": "P0", "author": "claude-a"})
			u.js(`window.__swaps = 0; window.__release()`, nil)
			u.never("перечитано под открытым выбором", `window.__swaps > 0`, 2*time.Second)
			check(u, "набранное пропало", `document.querySelector(".fr[data-field=tags] .yt-pop .q").value === "abc"`)
			u.key("Escape")
			u.waitFor("чужая правка пришла", `document.querySelector(".fr[data-field=priority] .prio").textContent.trim() === "P0"`, 5*time.Second)
		})
	})
	// Забытая вкладка: через пять минут тишины страница обновляется вокруг открытого выбора.
	t.Run("забытая вкладка", func(t *testing.T) {
		uiTest(t, func(u *U) {
			tk := openEvery(u, 10000)
			u.click(row("due"))
			u.wait("поле открыто", has(row("due")+" .yt-pop input"))
			u.setValue(row("due")+" .yt-pop input", "2027-01-15")
			u.patch(tk, map[string]any{"priority": "P0", "author": "claude-a"})
			u.js(`(() => { const now = Date.now.bind(Date); Date.now = () => now() + 6 * 60 * 1000; })()`, nil)
			u.waitFor("чужая правка пришла", `document.querySelector(".fr[data-field=priority] .prio").textContent.trim() === "P0"`, 15*time.Second)
			check(u, "дата пропала", `(document.querySelector(`+jsq(row("due")+" .yt-pop input")+`) || {}).value === "2027-01-15"`)
			if d := u.get(tk).Due; d != "" {
				u.Errorf("срок сохранён сам: %v", d)
			}
		})
	})
	// Комментарий набирают, пока идёт перечитывание после своей правки: текст и курсор остаются.
	t.Run("набранный комментарий", func(t *testing.T) {
		uiTest(t, func(u *U) {
			open(u)
			u.js(`window.__hold = true; void TB.refresh()`, nil)
			u.wait("ответ придержан", `window.__held.length === 1`)
			u.click("form[data-form=comment] textarea")
			u.typeText("Набра")
			released(u)
			u.typeText("но")
			check(u, "текст или курсор потерян", `document.querySelector("form[data-form=comment] textarea").value === "Набрано"`)
		})
	})
	// Своё списание отправляют и удаляют в самом выборе: он закрывается, время видно сразу.
	t.Run("списание времени", func(t *testing.T) {
		uiTest(t, func(u *U) {
			open(u)
			spent := row("spent")
			u.click(spent)
			u.fill(spent+" .yt-pop input[name=time]", "1h")
			u.click(spent + " .yt-pop form button")
			u.waitToast("Time logged", false)
			u.wait("выбор закрыт", "!"+has(spent+" .yt-pop"))
			u.wait("время видно", `document.querySelector(".fr[data-field=spent] .v").textContent.includes("1h")`)
			u.click(spent)
			u.click(spent + " .yt-pop [data-worklog-delete]")
			u.waitToast("Entry deleted", false)
			u.wait("выбор закрыт", "!"+has(spent+" .yt-pop"))
			u.wait("время снято", `!document.querySelector(".fr[data-field=spent] .v").textContent.includes("1h")`)
		})
	})
	// Контроль: правка заголовка на месте переживает ту же подмену (hooks в issue.js).
	t.Run("контроль: правка заголовка", func(t *testing.T) {
		uiTest(t, func(u *U) {
			open(u)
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
