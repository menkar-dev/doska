//go:build ui

package web

import (
	"path/filepath"
	"testing"
)

// Every name here is made up.
func TestBrowserGroupingBySystemFields(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("shop", "Shop")
		u.project("yard", "Yard")
		sp := u.sprint("shop", "Sprint 1", nil)
		for i, st := range []string{"done", "done", "ready", "in_progress"} {
			u.task("shop", "Sample "+st, map[string]any{"sprint": sp.ID, "status": st, "priority": []string{"P0", "P0", "P1", "P2"}[i]})
		}
		u.login()
		u.viewport(1280, 800)
		u.open("/?project=shop&sprint=")
		where := func() string {
			return u.jsStr(`[...document.querySelectorAll(".grp-tools .yt-seg > a, .grp-own > summary")].map((a) => { const r = a.getBoundingClientRect(); return [r.left, r.top, r.width].map(Math.round).join(","); }).join(" ")`)
		}
		was := where()
		u.click(".grp-own > summary")
		if dir := shotDir(); dir != "" {
			u.shot(filepath.Join(dir, "group-list.png"), 1280)
		}
		u.nav(func() { u.click(`.grp-own a[data-group-mode="priority"]`) })
		lane := func(p string) string { return `document.querySelector('.yt-lane[data-group="p:` + p + `"]')` }
		if got := where(); got != was {
			u.Errorf("the buttons moved: %s, was %s", got, was)
		}
		if u.jsBool(`(() => { const s = document.querySelector(".grp-own > summary > span"); return s.scrollWidth > s.clientWidth; })()`) {
			u.Errorf("the chosen field does not fit its button")
		}
		u.wait("finished lane folded", lane("0")+`.classList.contains("collapsed")`)
		if u.jsBool(lane("1") + `.classList.contains("collapsed")`) {
			u.Errorf("a lane with work in it is folded")
		}
		if dir := shotDir(); dir != "" {
			u.shot(filepath.Join(dir, "group-priority.png"), 1280)
		}
		u.click(`.yt-lane[data-group="p:0"] [data-group-toggle]`)
		u.open("/?project=shop&sprint=")
		u.wait("opening is remembered", lane("0")+` && !`+lane("0")+`.classList.contains("collapsed")`)
		u.click(`.yt-lane[data-group="p:1"] [data-add-card]`)
		u.wait("the window starts with the priority", `document.getElementById("dlg-issue").open && document.querySelector("#dlg-issue select[name=priority]").value === "P1"`)

		for mode, want := range map[string]string{"type": "task", "project": "shop"} {
			u.open("/?sprint=&lanes=" + mode)
			u.click(`.yt-lane [data-add-card]`)
			u.wait("the window starts with the "+mode, `document.getElementById("dlg-issue").open && document.querySelector("#dlg-issue select[name=`+mode+`]").value === "`+want+`"`)
		}

		// the last card of a lane finished while it is open: the lane stays
		mine := u.task("shop", "Alone", map[string]any{"sprint": sp.ID, "status": "in_progress", "priority": "P3"})
		u.open("/?project=shop&sprint=&lanes=priority")
		u.refreshMark()
		u.api("PATCH", "/api/tasks/"+id(mine.ID), map[string]any{"status": "review"}, nil)
		u.api("PATCH", "/api/tasks/"+id(mine.ID), map[string]any{"status": "qa"}, nil)
		u.api("PATCH", "/api/tasks/"+id(mine.ID), map[string]any{"status": "done"}, nil)
		u.waitRefreshed("finished")
		u.wait("done in an open lane", lane("3")+`?.hasAttribute("data-group-done") && !`+lane("3")+`.classList.contains("collapsed")`)

		u.js(`document.cookie = "tb_lang=ru; path=/"`, nil)
		u.open("/?project=shop&sprint=")
		if u.jsBool(`(() => { const s = document.querySelector(".grp-own > summary > span"); return s.scrollWidth > s.clientWidth; })()`) {
			u.Errorf("the chosen field does not fit its button in Russian")
		}
	})
}
