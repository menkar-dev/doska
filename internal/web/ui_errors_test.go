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
	})
}
