//go:build ui

package web

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const sourceURL = "https://github.com/menkar-dev/doska"

func TestBrowserTopBar(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		u.login()
		row := `[...document.querySelectorAll("header.top nav > a")].filter((a) => a.checkVisibility()).map((a) => a.getAttribute("href")).join(" ")`
		box := func(menu string) string {
			return `[...document.querySelectorAll("header.top details.` + menu + ` .menu-box a.o")].filter((a) => getComputedStyle(a).display !== "none").map((a) => a.getAttribute("href")).join(" ")`
		}
		// reachable: inside the window and the topmost thing where it is
		seen := func(menu string) string {
			return `[...document.querySelectorAll("header.top details.` + menu + ` .menu-box .o")].filter((e) => e.checkVisibility()).filter((e) => { const r = e.getBoundingClientRect(); return !(r.width && r.left >= 0 && r.right <= innerWidth && r.bottom <= innerHeight && e.contains(document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2))); }).map((e) => e.textContent.trim()).join(",")`
		}
		const short, all = "/dashboard / /backlog /sprints /reports", "/dashboard / /status /backlog /sprints /releases /search /reports /roadmap /activity"
		rowAt := func(w int) string {
			if w >= 1200 {
				return all + " /settings"
			}
			return short
		}
		for _, x := range []struct {
			lang string
			w, h int
		}{{"kk", 1440, 900}, {"kk", 1280, 720}, {"kk", 1200, 800}, {"kk", 761, 700}, {"kk", 390, 844}, {"en", 1440, 900}, {"ru", 1440, 900}, {"en", 390, 844}, {"ru", 390, 844}, {"ru", 800, 600}, {"ru", 1200, 800}, {"ru", 1280, 720}, {"en", 1199, 800}, {"ru", 1100, 720}, {"ru", 761, 700}, {"en", 761, 700}} {
			u.js(`document.cookie = "`+langCookie+`=`+x.lang+`; path=/"`, nil)
			u.viewport(x.w, x.h)
			u.open("/")
			if got := u.jsStr(row); got != rowAt(x.w) {
				u.Errorf("%s %d: the row is %q", x.lang, x.w, got)
			}
			if h := u.jsInt(`Math.round(document.querySelector("header.top").getBoundingClientRect().height)`); x.w > 760 && h > 60 {
				u.Errorf("%s %d: the bar takes two lines: %d", x.lang, x.w, h)
			}
			more, me := "/status /releases /search /roadmap /activity", "/account "+sourceURL
			switch {
			case x.w <= 760:
				me = "/account /settings " + sourceURL
			default:
				more += " /settings"
			}
			if got := u.jsStr(box("more")); got != more {
				u.Errorf("%d More: %q", x.w, got)
			}
			if got := u.jsStr(box("me")); got != me {
				u.Errorf("%d the avatar menu: %q", x.w, got)
			}
			// each of these is at one place: the header of a computer or the avatar menu of a phone
			for _, sel := range []string{"[data-command-open]", "[data-keys-help]", ":is(.hlang, form.lang)", `a[href="/settings"]`} {
				at := u.jsStr(`(() => { const on = [...document.querySelectorAll('header.top ' + ` + jsq(sel) + `)].filter((e) => { for (let n = e; n && !n.matches("header, .menu-box"); n = n.parentElement) if (getComputedStyle(n).display === "none") return false; return true; });
  return [on.filter((e) => !e.closest(".menu-box")).length, on.filter((e) => e.closest("details.me")).length].join(" "); })()`)
				want := "1 0"
				if x.w <= 760 {
					want = "0 1"
				} else if strings.HasPrefix(sel, "a[") && x.w < 1200 {
					want = "0 0" // inside "More"
				}
				if at != want {
					u.Errorf("%s %d %s: in the header and in the avatar menu %q, expected %q", x.lang, x.w, sel, at, want)
				}
			}
			if x.w >= 1200 {
				// the longest active section and a scrollbar take their room too
				u.open("/activity")
				if h := u.jsInt(`(() => { const t = document.querySelector("header.top"); t.style.marginRight = "17px"; return Math.round(Math.max(...[...t.children].filter((e) => e.checkVisibility()).map((e) => e.getBoundingClientRect().right)) - t.getBoundingClientRect().right); })()`); h > 0 {
					u.Errorf("%s %d: with a scrollbar the header does not fit by %d px", x.lang, x.w, h)
				}
				u.open("/")
			}
			if side := u.jsInt(`Math.round(Math.max(...[...document.querySelector("header.top").children].map((e) => e.getBoundingClientRect().right)) - innerWidth)`); x.w > 760 && side > 0 {
				u.Errorf("%s %d: the header does not fit by %d px", x.lang, x.w, side)
			}
			if side := u.jsInt(`document.documentElement.scrollWidth - document.documentElement.clientWidth`); side > 0 {
				u.Errorf("%s %d: sideways %d", x.lang, x.w, side)
			}
			// by keyboard: Enter opens, Escape closes and returns the focus
			menus := []string{"more", "me"}
			if x.w >= 1200 {
				menus = menus[1:]
			}
			for _, menu := range menus {
				u.js(`document.querySelector("header.top details.`+menu+` > summary").focus()`, nil)
				u.key("Enter")
				u.wait(menu+" is open", `document.querySelector("header.top details.`+menu+`").open`)
				if got := u.jsStr(seen(menu)); got != "" {
					u.Errorf("%s %d %s: out of reach %q", x.lang, x.w, menu, got)
				}
				u.key("Tab")
				u.wait("Tab goes into the menu", `!!document.activeElement.closest("details.`+menu+` .menu-box")`)
				u.key("Escape")
				u.wait(menu+" is closed", `!document.querySelector("header.top details.`+menu+`").open && document.activeElement === document.querySelector("header.top details.`+menu+` > summary")`)
			}
		}
		u.js(`document.cookie = "`+langCookie+`=en; path=/"`, nil)
		u.viewport(1440, 900)
		u.open("/")

		if dir := shotDir(); dir != "" {
			for _, w := range []int{1440, 1280, 1200, 1100} {
				u.shot(filepath.Join(dir, "nav-"+strconv.Itoa(w)+".png"), w)
			}
			u.viewport(1440, 900)
		}

		// one at a time, a press outside closes, a refresh does not
		u.viewport(1100, 900)
		u.click("header.top .more > summary")
		u.click("header.top .me > summary")
		u.wait("one at a time", `document.querySelectorAll("details.menu[open]").length === 1 && document.querySelector("header.top .me").open`)
		u.refreshEvery(200)
		u.never("a refresh closed the menu", `!document.querySelector("header.top .me").open`, 700e6)
		u.click(".board .colh .colh-t")
		u.wait("closed by a press outside", `!document.querySelector("details.menu[open]")`)

		// an open page of "More" is shown in the row
		u.nav(func() { u.menu("more", `header.top .more a[href="/roadmap"]`) })
		if got := u.jsStr(row); got != "/dashboard / /backlog /sprints /reports /roadmap" && got != "/dashboard / /backlog /sprints /roadmap /reports" {
			u.Errorf("on the roadmap: %q", got)
		}
		u.wait("marked", `document.querySelector("header.top nav > a.on").getAttribute("href") === "/roadmap"`)

		// the phone keeps the search behind its button
		u.viewport(390, 844)
		u.open("/")
		u.wait("hidden", `!document.querySelector("header.top .search input").checkVisibility()`)
		u.click("header.top [data-find-toggle]")
		u.wait("typing", `document.activeElement === document.querySelector("header.top .search input")`)
		u.js(`document.activeElement.blur()`, nil)
		u.wait("closed again", `!document.querySelector("header.top .search input").checkVisibility()`)
		u.key("/")
		u.wait("the key opens it", `document.activeElement === document.querySelector("header.top .search input")`)
	})
}
