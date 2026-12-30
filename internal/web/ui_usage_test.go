//go:build ui

package web

import (
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestBrowserUsageStatistics(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		u.task("alpha", "First card", nil)
		u.login()
		u.lang("ru")
		week := func(name string) int {
			return u.jsInt(`Number(document.querySelector('[data-counter="` + name + `"] td .num')?.textContent ?? 0)`)
		}

		// off: the browser sends nothing
		u.open("/backlog?group=epic")
		if u.jsBool(`document.body.hasAttribute("data-usage")`) {
			u.Fatalf("on by default")
		}
		u.js(`(window.__sent = 0, window.__fetch = fetch, window.fetch = (url, o) => { if (String(url).includes("/usage/")) __sent++; return __fetch(url, o); })`, nil)
		u.click(`[data-group-fold]`)
		u.js(`TBUsage.send()`, nil)
		if n := u.jsInt(`__sent`); n != 0 {
			u.Fatalf("sent while off: %d", n)
		}

		u.open("/settings/workspace#usage")
		u.click(`[data-usage-switch]`)
		u.waitToast("Подсчёт включён", false)

		u.open("/backlog?group=epic")
		u.js(`(async () => { await TB.refresh(); await TB.refresh() })()`, nil)
		u.click(`[data-group-fold]`)
		u.open("/")
		u.click(`.yt-filters > summary`)
		u.click(`header.top [data-new="issue"]`)
		u.fill(`#dlg-issue input[name=title]`, "never saved")
		u.click(`#dlg-issue [data-dialog-close]`)
		u.js(`TBUsage.send()`, nil)

		// the batch travels on its own, so the page is asked again until it is there
		for i := 0; ; i++ {
			u.open("/settings/usage")
			if week("use.fold_all") == 1 && week("use.filters_popup") == 1 && week("form.issue.dropped") == 1 {
				break
			}
			if i == 20 {
				u.Fatalf("fold %d, filters %d, dropped %d", week("use.fold_all"), week("use.filters_popup"), week("form.issue.dropped"))
			}
			time.Sleep(200 * time.Millisecond)
		}
		if n := week("screen.backlog"); n != 1 {
			u.Fatalf("the backlog, refreshed twice, counted %s times", strconv.Itoa(n))
		}

		if dir := shotDir(); dir != "" {
			// a few more so that the bars differ
			for _, p := range []string{"/", "/", "/", "/backlog", "/backlog", "/search?jql=text+~+zzz", "/reports"} {
				u.open(p)
			}
			for _, w := range []int{1280, 390} {
				u.open("/settings/usage")
				u.shot(filepath.Join(dir, "usage-page-ru-"+strconv.Itoa(w)+".png"), w)
				u.open("/settings/workspace")
				u.viewport(w, 900)
				u.js(`document.getElementById("usage").scrollIntoView()`, nil)
				u.shot(filepath.Join(dir, "usage-switch-ru-"+strconv.Itoa(w)+".png"), w)
			}
		}
		u.viewport(390, 844)
		u.open("/settings/usage")
		if w := u.jsInt(`document.documentElement.scrollWidth`); w > 390 {
			u.Errorf("wider than the phone: %d", w)
		}
		u.viewport(1440, 900)

		u.open("/settings/usage")
		u.click(`[data-usage-delete]`)
		u.wait("all gone", `!document.querySelector("[data-counter]") && !!document.querySelector('[data-unused="use.fold_all"]')`)
	})
}
