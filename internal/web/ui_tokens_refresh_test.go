//go:build ui

package web

import "testing"

func TestBrowserTokensSurviveRefresh(t *testing.T) {
	uiTest(t, func(u *U) {
		u.person("mia")
		u.loginUser("mia", "mia-password-1")
		u.open("/account")
		u.wait("no tokens yet", `document.querySelector("[data-tokens-list]").textContent !== ""`)
		// The answer to a token write is held until window.__release.
		u.js(`(() => { const real = window.fetch; window.fetch = (url, o) => { const p = real(url, o);
			if (!o || o.method === "GET" || !String(url).includes("/tokens")) return p;
			return p.then((r) => new Promise((ok) => { window.__release = () => { window.__release = null; ok(r); }; })); }; })()`, nil)
		answerAfterRefresh := func(desc string) {
			u.wait(desc+": answer held", `!!window.__release`)
			u.refreshMark()
			u.waitRefreshed(desc)
			u.js(`window.__release()`, nil)
		}

		u.clickUntil(`[data-token-new]`, "new token dialog", `document.querySelector("#dlg-token-new").open`)
		u.fill(`#dlg-token-new input[name=name]`, "laptop")
		u.click(`#dlg-token-new button.primary`)
		answerAfterRefresh("create")
		u.wait("token shown", `document.querySelector("#dlg-token-once").open`)
		u.click(`#dlg-token-once button.primary`)
		u.wait("in the list", `document.querySelectorAll("#main tr[data-token]").length === 1`)
		if got := u.toast(); got != "" {
			t.Errorf("toast after create: %q", got)
		}

		u.click(`#main [data-token-revoke]`)
		answerAfterRefresh("revoke")
		u.waitToast("revoked", false)
		u.wait("revoked in the list", `!!document.querySelector("#main tr[data-token].archived")`)
	})
}
