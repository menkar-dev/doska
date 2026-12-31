//go:build ui

package web

import (
	"fmt"
	"strings"
	"testing"
)

const (
	luaReady = `!!document.querySelector("[data-code][data-ready]") && /No mistakes|:/.test(document.querySelector("[data-lua-state]").textContent)`
	luaText  = `[...document.querySelectorAll(".cm-line")].map((l) => l.textContent).join("\n")`
)

func (u *U) luaFile(name string) {
	u.click(fmt.Sprintf(`[data-lua-files] [data-file="%s"]`, name))
	u.wait("open "+name, fmt.Sprintf(`document.querySelector("[data-lua-files] .on [data-file]").dataset.file === %q`, name))
}

// luaPut puts the cursor after the first occurrence of a text and types there.
func (u *U) luaPut(after, text string) {
	u.js(fmt.Sprintf(`(() => {
		const ls = [...document.querySelectorAll(".cm-line")], l = ls.find((x) => x.textContent.includes(%q));
		const w = document.createTreeWalker(l, NodeFilter.SHOW_TEXT); let left = l.textContent.indexOf(%q) + %d, n;
		document.querySelector(".cm-content").focus();
		while ((n = w.nextNode())) { if (left <= n.length) { getSelection().collapse(n, left); return; } left -= n.length; }
	})()`, after, after, len([]rune(after))), nil)
	u.wait("the cursor is in place", `document.activeElement.classList.contains("cm-content")`)
	if text != "" {
		u.typeText(text)
	}
	// the editor scrolls to the cursor in the next frame, a click in between would miss
	u.js(`new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(() => setTimeout(r, 50))))`, nil)
}

func TestBrowserLuaEditorFromTemplateToInstalled(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("beta", "Beta")
		u.login()
		u.open("/settings/workspace")
		u.clickJS(`[data-new="rule"]`)
		u.wait("dialog", `!!document.querySelector("#dlg-rule[open]")`)
		u.fill(`#dlg-rule [name="name"]`, "Asks for a reviewer")
		u.nav(func() { u.clickJS(`#dlg-rule button.primary`) })
		u.wait("editor", luaReady)
		if !u.jsBool(`document.querySelector("[data-lua-save]").textContent.includes("0.1.0") && !!document.querySelector(".tok-keyword")`) {
			u.Errorf("the template: save %q", u.text("[data-lua-save]"))
		}

		// a mistake is named at its line while typing, and goes with it
		u.luaPut("event =", " )")
		u.wait("the mistake", `document.querySelector("[data-lua-state]").textContent.includes("main.lua:3") && !!document.querySelector(".cm-lintRange-error")`)
		u.key("Backspace")
		u.key("Backspace")
		u.wait("no mistake", `document.querySelector("[data-lua-state]").textContent === "No mistakes" && !document.querySelector(".cm-lintRange-error")`)

		// members of the event, then statuses of the board as values
		u.luaPut("is not there", "\ndoska.validate \"x\" { event = \"status\", run = function(e) local x = e.issue.")
		u.wait("fields", `[...document.querySelectorAll(".cm-completionLabel")].some((x) => x.textContent === "estimate") && document.querySelector(".cm-tooltip-autocomplete").textContent.includes("integer?")`)
		u.typeText("estimate == nil and e.to.key == \"")
		u.wait("statuses", `[...document.querySelectorAll(".cm-completionLabel")].some((x) => x.textContent === "in_progress")`)
		u.typeText("done\" end }")
		u.key("Escape")

		u.clickUntil("[data-lua-run]", "the run", `!document.querySelector("[data-lua-out]").textContent.includes("will be here")`)
		u.wait("tests", `document.querySelectorAll("[data-lua-out] li.pass").length === 3`)

		u.nav(func() { u.click("[data-lua-save]") })
		u.wait("saved page", luaReady)
		if !strings.Contains(u.url(), "/settings/extensions/asks-for-a-reviewer") || !strings.Contains(u.text("[data-ext-head]"), "Not installed") {
			u.Errorf("after the first save: %s %q", u.url(), u.text("[data-ext-head]"))
		}
		u.nav(func() { u.clickJS(`[data-ext-version]`) })
		u.wait("installed", luaReady)

		// the next version takes the next number by itself and waits to be installed
		u.luaPut("Nobody is assigned to", " the issue")
		u.wait("next number", `document.querySelector("[data-lua-save]").textContent.includes("0.1.1") && !document.querySelector("[data-lua-save]").disabled`)
		// somebody else has taken the number: refused once, then the next one is offered
		u.js(`(async () => {
			const files = [...document.querySelectorAll("pre[data-name]")].map((p) => ({name: p.dataset.name, text: p.textContent.replace('"0.1.0"', '"0.1.1"')}));
			await TB.api("POST", "/api/v1/extensions/asks-for-a-reviewer/versions", {files}); return 1; })()`, nil)
		u.clickUntil("[data-lua-save]", "the next number", `document.querySelector("[data-lua-save]").textContent.includes("0.1.2")`)
		u.clickUntil("[data-lua-save]", "three versions", `document.querySelectorAll("#versions [data-version]").length === 3 && document.querySelector("#versions [data-ext-version]").textContent === "Install"`)
		if !strings.Contains(u.text("#versions .ext-line:last-child"), "In use") {
			u.Errorf("the installed version has changed: %q", u.text("#versions"))
		}
		u.js(`(() => { const s = document.querySelector("[data-lua-compare]"); s.selectedIndex = 3; s.dispatchEvent(new Event("change")); })()`, nil)
		u.wait("the difference", `!!document.querySelector(".cm-deletedChunk") && !!document.querySelector(".cm-changedLine")`)
	})
}

func TestBrowserLuaEditorKeyboardAndReaders(t *testing.T) {
	uiTest(t, func(u *U) {
		u.login()
		u.open("/settings/new-rule?id=keys&name=Keys")
		u.wait("editor", luaReady)
		u.luaPut("event", "")
		u.key("Tab")
		if !u.jsBool(`document.activeElement.classList.contains("cm-content")`) {
			u.Errorf("Tab left the editor without Esc")
		}
		u.key("Escape")
		u.key("Tab")
		u.wait("Tab after Esc goes on", `!document.activeElement.classList.contains("cm-content")`)
		if n := u.jsInt(`performance.getEntriesByType("resource").filter((x) => !x.name.startsWith(location.origin)).length`); n != 0 {
			u.Errorf("requests to other servers: %d", n)
		}

		// files come and go, another version asks before it drops what was typed
		u.js(`TB.api("POST", "/api/v1/extensions/keys/versions", {new: true, files: [...document.querySelectorAll("pre[data-name]")].map((p) => ({name: p.dataset.name, text: p.textContent}))}).then(() => 1)`, nil)
		u.open("/settings/extensions/keys")
		u.wait("editor", luaReady)
		u.luaFile("tests/rule.lua")
		u.click(`[data-remove="tests/rule.lua"]`)
		u.wait("the file is gone", `!document.querySelector("[data-file='tests/rule.lua']") && !document.querySelector("[data-lua-save]").disabled`)
		u.answerDialogs("words.lua")
		u.click("[data-lua-add]")
		u.wait("a new file", `document.querySelector("[data-lua-files] .on [data-file]").dataset.file === "words.lua"`)
		u.typeText("return {")
		u.wait("its mistake", `document.querySelector("[data-lua-state]").textContent.includes("words.lua")`)
		pick := `(() => { const s = document.querySelector("[data-lua-version]"); s.dispatchEvent(new Event("change")); })()`
		u.js(pick, nil)
		u.wait("as saved", `!!document.querySelector("[data-file='tests/rule.lua']") && !document.querySelector("[data-file='words.lua']") && document.querySelector("[data-lua-save]").disabled`)

		if d := strings.Join(u.dialogs(), "|"); !strings.Contains(d, "Name of the file") || !strings.Contains(d, "Leave them?") {
			u.Errorf("the questions asked: %q", d)
		}

		u.viewport(390, 800)
		u.open("/settings/new-rule?id=keys&name=Keys")
		if !u.jsBool(`!document.querySelector(".cm-editor") && !document.querySelector('script[src*="vendor"]') && document.querySelector('pre[data-name="main.lua"]').getClientRects().length > 0
			&& document.documentElement.scrollWidth <= innerWidth`) {
			u.Errorf("a phone does not get the plain text")
		}
	})
}
