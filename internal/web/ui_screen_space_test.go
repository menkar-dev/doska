//go:build ui

package web

import (
	"fmt"
	"testing"
)

const screenCards = 14

// screenSeed is a sprint of long titles with labels, dates and blockers in eight columns.
func (u *U) screenSeed() (blocker, held int64) {
	wf := u.workflow("Space", laneStatuses, nil)
	u.projectWithWorkflow("spc", "Space", wf)
	sp := u.sprint("", "Sprint with a rather long name for a phone", nil)
	u.startSprint(sp.ID)
	b := u.task("spc", "The lock does not answer within ten seconds, the rider sees nothing and walks away from the rack", nil)
	extra := func(st string) map[string]any {
		return map[string]any{"sprint": id(sp.ID), "status": st, "estimate": 2, "tags": []string{"payments", "mobile"}, "due": "2031-01-12", "create_labels": true}
	}
	for _, st := range laneStatuses[:4] {
		for i := 0; i < 6; i++ {
			x := extra(st.Key)
			if st.Category == "backlog" {
				delete(x, "sprint")
			}
			u.task("spc", "Show the nearest rack with a free slot when the ride ends", x)
		}
	}
	m := extra("ready")
	m["blocked_by"], m["priority"] = []int64{b.ID}, 0
	h := u.task("spc", "Refund the deposit within an hour after the bike is returned", m)
	for i := 0; i < 24; i++ {
		u.task("spc", fmt.Sprintf("Backlog issue number %d", i), nil)
	}
	return b.ID, h.ID
}

func TestBrowserScreenSpace(t *testing.T) {
	uiTest(t, func(u *U) {
		_, held := u.screenSeed()
		u.login()
		card := jsq(cardSel(held))

		u.viewport(1440, 900)
		u.open("/?project=spc&sprint=active")
		u.wait("the board", `!!document.querySelector(`+card+`)`)
		whole := u.jsInt(`(() => { const b = document.querySelector("#main .board").getBoundingClientRect(); return [...document.querySelectorAll(".board .card")].filter((c) => { const r = c.getBoundingClientRect(); return r.bottom <= Math.min(innerHeight, b.bottom) && r.right <= b.right; }).length; })()`)
		if whole < screenCards {
			u.Errorf("1440: %d whole cards, expected %d", whole, screenCards)
		}
		var c struct {
			PrioOff, Lines, Grew float64
			Key, Title, Word     string
		}
		u.js(`(() => { const c = document.querySelector(`+card+`), mid = (e) => { const r = e.getBoundingClientRect(); return r.top + r.height / 2; };
  const a = c.querySelector(".blk"), w = c.querySelector(".blk-w").getBoundingClientRect();
  return {PrioOff: Math.abs(mid(c.querySelector(".prio")) - mid(c.querySelector(".tid"))), Lines: Math.abs(mid(c.querySelector(".blockers")) - mid(c.querySelector(".bot"))), Key: c.querySelector(".blk-key").textContent, Title: a.title, Word: w.width <= 1 ? "" : "seen"}; })()`, &c)
		if c.PrioOff > 4 || c.Lines > 4 || c.Key == "" || c.Title == "" || c.Word != "" {
			u.Errorf("card M: %+v", c)
		}
		h := `document.querySelector(` + card + `).getBoundingClientRect().height`
		before := u.jsInt(`Math.round(` + h + `)`)
		var at struct{ X, Y float64 }
		u.js(`(() => { const r = document.querySelector(`+card+` + " .title").getBoundingClientRect(); return {X: r.left + r.width / 2, Y: r.top + r.height / 2}; })()`, &at)
		u.cdp("Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": at.X, "y": at.Y})
		u.wait("the tools", `getComputedStyle(document.querySelector(`+card+` + " .card-tools")).opacity === "1"`)
		if after := u.jsInt(`Math.round(` + h + `)`); after != before {
			u.Errorf("the card grows under the pointer: %d, then %d", before, after)
		}

		u.open("/backlog?project=spc")
		u.wait("the backlog", `!!document.querySelector(".backlog > .row")`)
		if h := u.jsInt(`Math.round(Math.max(...[...document.querySelectorAll(".backlog > .row")].map((r) => r.getBoundingClientRect().height)))`); h > 33 {
			u.Errorf("a backlog row with a mouse is %d px", h)
		}

		// the licence asks for the source to stay one step away
		if u.count("footer.foot") != 0 || u.count(`header.top details.me a.about[href="`+sourceURL+`"]`) != 1 {
			u.Errorf("the source link is not in the avatar menu only")
		}

		for _, lang := range []string{"en", "ru"} {
			u.js(`document.cookie = "`+langCookie+`=`+lang+`; path=/"`, nil)
			u.viewport(1280, 720)
			u.open("/search?jql=project+%3D+spc")
			u.wait("the results", `!!document.querySelector(".search-results")`)
			if side := u.jsInt(`document.documentElement.scrollWidth - document.documentElement.clientWidth`); side > 0 {
				u.Errorf("%s: search at 1280 is wider than the window by %d: %s", lang, side, u.jsStr(`[...document.querySelectorAll("body *")].filter((e) => e.getBoundingClientRect().right > document.documentElement.clientWidth + .5).map((e) => e.tagName + "." + e.className + " " + Math.round(e.getBoundingClientRect().right)).slice(0, 12).join("; ")`))
			}
		}

		u.viewport(390, 844)
		u.open("/?project=spc&sprint=active")
		u.wait("the phone board", `!!document.querySelector(`+card+`)`)
		var m struct {
			First, Bar, BarRight, Name float64
			Cut                        bool
			Target                     float64
		}
		u.js(`(() => { const s = document.querySelector(".yt-sprint"), b = s.querySelector("b"), bar = s.querySelector(".bar-mini").getBoundingClientRect();
  return {First: Math.min(...[...document.querySelectorAll(".board .card")].map((c) => c.getBoundingClientRect().top)), Bar: bar.width, BarRight: bar.right, Name: Math.abs(bar.top + bar.height / 2 - b.getBoundingClientRect().top - b.getBoundingClientRect().height / 2),
    Cut: b.scrollWidth > b.clientWidth, Target: Math.min(...[...document.querySelectorAll(".yt-seg > *")].map((e) => e.getBoundingClientRect().height))}; })()`, &m)
		// the switch of groups has a line to itself
		if m.First > 320 || m.Bar < 30 || m.BarRight > 390 || m.Name > 4 || !m.Cut || m.Target < 36 {
			u.Errorf("phone: %+v", m)
		}
		u.open("/backlog?project=spc")
		u.wait("the phone backlog", `!!document.querySelector(".backlog > .row")`)
		if h := u.jsInt(`Math.round(Math.min(...[...document.querySelectorAll(".backlog > .row")].map((r) => r.getBoundingClientRect().height)))`); h < 36 {
			u.Errorf("a backlog row on a phone is %d px", h)
		}

		u.viewport(1440, 900)
		u.simpleProject("fair", "Winter fair")
		u.open("/?project=fair")
		u.wait("the simple menu", `!!document.querySelector("#smenu a.about[href='`+sourceURL+`']")`)
		u.open("/dashboard")
		u.logout()
		u.open("/login")
		if u.count(`main.login a[href="`+sourceURL+`"]`) != 1 {
			u.Errorf("the sign-in page lost the source link")
		}
	})
}

// the whole of the status colour is on the heading of a column, and the text stays readable on it
func TestBrowserColumnHeadings(t *testing.T) {
	uiTest(t, func(u *U) {
		u.screenSeed()
		u.login()
		u.viewport(1440, 900)
		u.open("/?project=spc&sprint=active")
		u.wait("the headings", `document.querySelectorAll(".board .colh").length > 3`)
		if bad := u.jsStr(`[...document.querySelectorAll(".colh")].filter((h) => { const s = getComputedStyle(h); return s.borderTopWidth !== "4px" || (!h.classList.contains("collapsed") && h.getBoundingClientRect().height > 36.5) || getComputedStyle(h, "::before").content !== "none"; }).map((h) => h.dataset.col).join()`); bad != "" {
			u.Errorf("no bar, taller than before, or a dot: %s", bad)
		}
		colors := []string{"#868e96", "#3b5bdb", "#b54708", "#2b8a3e", "#adb5bd", "#74c0fc"}
		for _, s := range laneStatuses {
			colors = append(colors, s.Color)
		}
		for _, theme := range []string{"light", "dark"} {
			u.cdp("Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{{"name": "prefers-color-scheme", "value": theme}}})
			for _, col := range colors {
				if col == "" {
					continue
				}
				for _, over := range []bool{false, true} {
					low := u.jsStr(fmt.Sprintf(`(() => { const h = document.querySelector(".board .colh:not(.collapsed):not([data-col^=panel])"); h.style.setProperty("--st", %s); h.classList.toggle("over", %t);
  const cv = document.createElement("canvas").getContext("2d", {willReadFrequently: true});
  const lum = (c) => { cv.fillStyle = c; cv.fillRect(0, 0, 1, 1); const [r, g, b] = [...cv.getImageData(0, 0, 1, 1).data].map((v) => v / 255).map((v) => v <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4); return .2126 * r + .7152 * g + .0722 * b; };
  const bg = lum(getComputedStyle(h).backgroundColor);
  return [".colh-t", ".n"].map((s) => { const l = lum(getComputedStyle(h.querySelector(s)).color); return [s, (Math.max(l, bg) + .05) / (Math.min(l, bg) + .05)]; }).filter((x) => x[1] < 4.5).map((x) => x[0] + " " + x[1].toFixed(2)).join(); })()`, jsq(col), over))
					if low != "" {
						u.Errorf("%s %s over=%t: contrast %s", theme, col, over, low)
					}
				}
			}
		}
	})
}

func (u *U) cdp(method string, params map[string]any) {
	if err := u.p.call(u.ctx, method, params, nil); err != nil {
		u.Fatalf("%s: %v", method, err)
	}
}
