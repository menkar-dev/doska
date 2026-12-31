//go:build ui

package web

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

func TestBrowserLuaTrial(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("beta", "Beta")
		it := u.task("beta", "Label the crates", map[string]any{"status": "ready"})
		u.login()
		pack := extZip(t, "note", "1.0.0", `print("from", e.from.key) if e.to.key == "in_progress" then error("no such label") end return doska.warn("Look again: " .. e.issue.title)`)
		u.js(fmt.Sprintf(`(async () => {
			await TB.api("POST", "/api/v1/extensions", {package: %q});
			await TB.api("PUT", "/api/v1/projects/beta/extensions/note", {on: true, strict: false});
			await TB.api("PATCH", "/api/v1/issues/%d", {status: "in_progress"}); return 1; })()`, base64.StdEncoding.EncodeToString(pack), it.ID), nil)

		u.open("/settings/extensions/note")
		u.wait("editor", luaReady)
		if s := u.text("#answers"); !strings.Contains(s, "Broke") || !strings.Contains(s, it.Key) || !strings.Contains(s, " ms") {
			u.Errorf("the latest answers: %q", s)
		}
		// a failed run again, with what it prints
		u.clickJS(`[data-trial-again]`)
		u.wait("the same failure", `(() => { const o = document.querySelector("[data-trial-out]"); return o.textContent.includes("no such label") && o.querySelector("pre").textContent === "from\tready"; })()`)

		// another move, on the code in the editor and not on the saved one
		u.luaPut("Look ag", "XX")
		u.js(`(() => { const s = document.querySelector('[data-trial] [name="to"]'); s.value = "review"; })()`, nil)
		u.clickJS(`[data-trial] form button`)
		u.wait("the answer", `document.querySelector("[data-trial-out]").textContent.includes("Look agXXain: Label the crates")`)
		u.clickJS(`[data-trial-save]`)
		u.wait("the test", `document.querySelector("[data-lua-files] .on [data-file]").dataset.file === "tests/trial.lua"`)
		if s := u.jsStr(luaText); strings.Contains(s, "crates") || !strings.Contains(s, "Made-up title") {
			u.Errorf("the saved test: %s", s)
		}
		u.clickUntil("[data-lua-run]", "it passes", `document.querySelectorAll("[data-lua-out] li.pass").length === 1`)

		u.viewport(390, 844)
		u.open("/settings/extensions/note")
		u.wait("no overflow on a phone", `document.documentElement.scrollWidth <= innerWidth`)
		u.fill(`[data-trial] [name="issue"]`, it.Key)
		u.js(`document.querySelector('[data-trial] [name="issue"]').dispatchEvent(new Event("change"))`, nil)
		u.wait("statuses", `!document.querySelector('[data-trial] [name="to"]').disabled`)
		u.js(`document.querySelector('[data-trial] [name="to"]').value = "review"`, nil)
		u.clickJS(`[data-trial] form button`)
		u.wait("on a phone too", `document.querySelector("[data-trial-out]").textContent.includes("Look again") && !document.querySelector("[data-trial-save]") && document.documentElement.scrollWidth <= innerWidth`)
	})
}
