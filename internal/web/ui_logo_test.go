//go:build ui

package web

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBrowserLogoHover(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("logo", "Logo")
		u.login()
		media := func(theme, motion string) {
			u.p.call(u.ctx, "Emulation.setEmulatedMedia", map[string]any{"features": []map[string]any{
				{"name": "prefers-color-scheme", "value": theme}, {"name": "prefers-reduced-motion", "value": motion}}}, nil)
		}
		mouse := func(x, y float64) {
			u.p.call(u.ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": x, "y": y}, nil)
		}
		const bars = `[...document.querySelectorAll(".brand-mark rect")].map(r => getComputedStyle(r).height).join(" ")`
		const rest, moved = "14px 9.5px 5.5px", "5.5px 9.5px 14px"
		is := func(want string) string { return bars + ` === "` + want + `"` }
		const width = `document.querySelector(".brand").getBoundingClientRect().width.toFixed(2)`
		// A container has no mouse: first a touch screen is played, then the condition is lifted.
		withMouse := func() {
			if u.jsBool(`matchMedia("(hover: hover)").matches`) {
				return
			}
			x, y := u.point(".brand")
			mouse(x, y)
			u.never("bars move without a mouse", bars+` !== "`+rest+`"`, 500*time.Millisecond)
			mouse(600, 500)
			if !u.jsBool(`(() => { let n = 0;
  for (const s of document.styleSheets) for (const r of s.cssRules)
    if (r.media && r.cssText.includes(".brand-mark")) { r.media.mediaText = r.media.mediaText.replace("(hover: hover)", "all"); n++; }
  return n === 1; })()`) {
				u.Fatalf("the rule of the logo is not found")
			}
		}
		for _, theme := range []string{"light", "dark"} {
			media(theme, "no-preference")
			u.open("/?project=logo")
			withMouse()
			mouse(600, 500)
			u.wait("bars at rest", is(rest))
			before := u.jsStr(width)
			x, y := u.point(".brand")
			mouse(x, y)
			u.wait("bars moved", is(moved))
			if d := os.Getenv("QA_SHOTS"); d != "" {
				os.MkdirAll(d, 0o755)
				u.shot(filepath.Join(d, "logo-"+theme+".png"), 1280)
			}
			if after := u.jsStr(width); after != before {
				u.Errorf("%s: the logo changed its width: %s, was %s", theme, after, before)
			}
			mouse(600, 500)
			u.wait("bars back", is(rest))
		}
		u.key("Tab")
		u.js(`document.querySelector(".brand").focus()`, nil)
		u.wait("bars moved on focus", is(moved))
		u.js(`document.activeElement.blur()`, nil)
		u.wait("bars back without focus", is(rest))
		media("light", "reduce")
		x, y := u.point(".brand")
		mouse(x, y)
		u.wait("bars changed with reduced motion", is(moved))
		if got := u.jsStr(`getComputedStyle(document.querySelector(".brand-mark rect")).transitionProperty`); got != "none" {
			u.Errorf("reduced motion: transition of %s", got)
		}
	})
}
