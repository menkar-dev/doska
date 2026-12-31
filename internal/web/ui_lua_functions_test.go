//go:build ui

package web

import "testing"

func TestBrowserLuaFunctions(t *testing.T) {
	uiTest(t, func(u *U) {
		u.login()
		u.open("/settings/new-rule?id=fns&name=Functions")
		u.wait("editor", luaReady)
		u.luaPut("is not there", "\ndoska.validate \"x\" { event = \"status\", run = function(e)\n  print(\"moves to\", e.to.key)\n  local bugs = doska.")
		u.wait("the functions", `["pick", "date_add", "date_diff"].every((n) => [...document.querySelectorAll(".cm-completionLabel")].some((x) => x.textContent === n))`)
		u.typeText("pik(e.issue.labels, \"bug\") end }")
		u.key("Escape")
		u.wait("the slip", `document.querySelector("[data-lua-state]").textContent.includes("perhaps doska.pick") && document.querySelector(".cm-lintRange-error").textContent === "pik"`)
		u.luaPut("doska.pi", "c")
		u.key("Escape")
		u.wait("no slip", `document.querySelector("[data-lua-state]").textContent === "No mistakes"`)
		u.clickUntil("[data-lua-run]", "what is printed", `document.querySelectorAll("[data-lua-out] li.pass pre").length === 3 && document.querySelector("[data-lua-out] pre").textContent === "moves to\tdone"`)
	})
}
