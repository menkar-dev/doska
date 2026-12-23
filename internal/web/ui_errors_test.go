//go:build ui

package web

import "testing"

const jqlAlert = `.jql-err.pinned:not([hidden])`

// Enter с неверным запросом не уводит со страницы; вариант кнопкой подставляется и ищется.
func TestBrowserJqlErrorPopup(t *testing.T) {
	uiTest(t, func(u *U) {
		u.jqlSeed()
		for _, sel := range []string{`input[name=jql]`, `input[name=bq]`} {
			u.open("/?project=ys")
			u.js(`window.__same = true`, nil)
			u.fill(sel, "statsu = done")
			u.js(`document.querySelector("`+sel+`").focus()`, nil)
			u.key("Enter")
			u.wait("сообщение "+sel, `!!document.querySelector("`+jqlAlert+` button")`)
			if !u.jsBool(`(() => { const i = document.querySelector("` + sel + `"); return window.__same && i.value === "statsu = done" && document.activeElement === i && i.selectionStart === 0 && !!document.getElementById(i.getAttribute("aria-describedby")) })()`) {
				u.Errorf("%s: страница, текст или каретка потеряны", sel)
			}
			u.key("ArrowDown")
			u.nav(func() { u.key("Enter") })
			if got := u.jsStr(`document.querySelector("` + sel + `").value`); got != "status = done" {
				u.Errorf("%s: после варианта %q", sel, got)
			}
		}
		u.open("/search")
		u.fill("#jql", "type == bug")
		u.js(`document.querySelector("#jql").focus()`, nil)
		u.key("Enter")
		u.wait("сообщение", `!!document.querySelector("`+jqlAlert+`")`)
		u.key("Escape")
		u.wait("Esc", `!document.querySelector("`+jqlAlert+`")`)
	})
}

// Щелчок мимо закрывает сообщение, не открывает его снова, а обновление страницы не стирает набранное.
func TestBrowserJqlErrorClickAwayKeepsText(t *testing.T) {
	uiTest(t, func(u *U) {
		u.jqlSeed()
		u.open("/?project=ys")
		u.js(`document.querySelector("input[name=jql]").focus()`, nil)
		u.fill("input[name=jql]", "statsu = done")
		u.key("Enter")
		u.wait("сообщение", `!!document.querySelector("`+jqlAlert+`")`)
		u.js(`document.body.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true })); const i = document.querySelector("input[name=jql]");
			i.dispatchEvent(new Event("change", { bubbles: true })); i.blur(); window.__old = i; setTimeout(() => { window.__later = true }, 600)`, nil)
		u.wait("пауза", `window.__later === true`)
		if u.jsBool(`!!document.querySelector("` + jqlAlert + `")`) {
			u.Errorf("сообщение открылось снова")
		}
		u.js(`(async () => { await TB.refresh(); window.__fresh = true })()`, nil)
		u.wait("страница перечитана", `window.__fresh && document.querySelector("input[name=jql]") !== window.__old`)
		if got := u.jsStr(`document.querySelector("input[name=jql]").value`); got != "statsu = done" {
			u.Errorf("после обновления страницы в поле %q", got)
		}
	})
}

// Действие при истёкшем входе не уводит со страницы.
func TestBrowserSessionExpiredKeepsPage(t *testing.T) {
	uiTest(t, func(u *U) {
		u.jqlSeed()
		u.open("/backlog")
		u.js(`(async () => { window.__same = true; window.fetch = async () => new Response('{"error":"no"}', { status: 401 });
			try { await TB.api("POST", "/api/v1/issues", {}) } catch (e) {} })()`, nil)
		u.wait("сообщение о входе", `!!document.querySelector("#neterr a[target=_blank]")`)
		if !u.jsBool(`window.__same === true && location.pathname === "/backlog"`) {
			u.Errorf("страница ушла")
		}
		u.js(`(async () => { window.fetch = async () => new Response("{}", { status: 200 }); await TB.api("GET", "/api/v1/issues") })()`, nil)
		u.wait("плашка снята после удачного вызова", `!document.querySelector("#neterr")`)
	})
}
