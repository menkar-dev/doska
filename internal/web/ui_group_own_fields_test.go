//go:build ui

package web

import (
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Every name and value here is made up.
func TestBrowserGroupingByOwnFields(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("shop", "Shop")
		sp := u.sprint("shop", "Sprint 1", nil)
		u.api("POST", "/api/v1/fields", map[string]any{"name": "Platform", "type": "select", "options": []map[string]any{
			{"name": "Web", "color": "#2f6fed"}, {"name": "Android", "color": "#2e9e5b"}, {"name": "Desktop application for the warehouse terminals"}}}, nil)
		u.api("POST", "/api/v1/fields", map[string]any{"name": "Reviewer of the release notes", "type": "user"}, nil)
		for i := range 10 {
			u.api("POST", "/api/v1/fields", map[string]any{"name": "Extra choice " + strconv.Itoa(i), "type": "select", "options": []map[string]any{{"name": "One"}}}, nil)
		}
		vera := u.person("vera")
		u.login()
		if got := u.send("PUT", "/api/v1/projects/shop/access/members", fmt.Sprintf(`{"subject_kind":"user","subject":"%d","role":"developer"}`, vera.ID)); got != "200" {
			u.Fatalf("member: %s", got)
		}
		var ids []int64
		for i, p := range []string{"web", "android", "", "web", "desktop_application_for_the_warehous", "android", "", "web"} {
			fields := map[string]any{}
			if p != "" {
				fields["cf_platform"] = p
			}
			if i%3 == 0 {
				fields["cf_reviewer_of_the_release_notes"] = "vera"
			}
			more := map[string]any{"estimate": []int{1, 2, 3, 5, 8}[i%5], "fields": fields, "assignee": []string{"ann", "bob"}[i%2]}
			if i < 6 {
				more["sprint"], more["status"] = sp.ID, []string{"ready", "in_progress", "review"}[i%3]
			}
			ids = append(ids, u.task("shop", "Sample issue "+strconv.Itoa(i+1), more).ID)
		}
		where := func() string {
			return u.jsStr(`[...document.querySelectorAll(".grp-tools .yt-seg > a, .grp-own > summary")].map((a) => { const r = a.getBoundingClientRect(); return [r.left, r.top + scrollY, r.width].map(Math.round).join(","); }).join(" ")`)
		}
		paths := []string{"/?project=shop&sprint=", "/backlog?project=shop", "/search?jql=" + url.QueryEscape("project = shop"), "/sprints?project=shop", "/sprints/plan?project=shop"}
		for _, view := range []struct {
			w    int
			lang string
		}{{1280, "en"}, {1280, "ru"}, {390, "en"}, {390, "ru"}} {
			w := view.w
			u.viewport(w, 800)
			u.js(`document.cookie = "tb_lang=`+view.lang+`; path=/"`, nil)
			for _, path := range paths {
				u.open(path)
				want := where()
				choose := func(mode string) {
					u.click(".grp-own > summary")
					if u.jsBool(`(() => { const r = document.querySelector(".grp-own > .menu-box").getBoundingClientRect(); return r.left < 0 || r.right > innerWidth + 1 || r.height > innerHeight * 0.7; })()`) {
						u.Errorf("%d %s: the list of fields leaves the window: %s", w, path, u.jsStr(`JSON.stringify(document.querySelector(".grp-own > .menu-box").getBoundingClientRect())`))
					}
					u.nav(func() { u.click(`.grp-own a[data-group-mode="` + mode + `"]`) })
				}
				for _, mode := range []string{"cf_platform", "cf_reviewer_of_the_release_notes"} {
					choose(mode)
					u.open(path)
					if dir := shotDir(); dir != "" {
						u.open(path)
						u.shot(filepath.Join(dir, fmt.Sprintf("diag-%d-%s-%s-%s.png", w, view.lang, strings.NewReplacer("/", "_", "?", "_").Replace(path[:9]), mode)), w)
						u.viewport(w, 800)
					}
					u.wait(path+": remembered", `document.querySelector("[data-group-current]").dataset.groupCurrent === "`+mode+`" && document.querySelectorAll("[data-group]").length > 1`)
					if got := where(); got != want {
						u.Errorf("%v %s, by %s: the buttons moved: %s, was %s", view, path, mode, got, want)
					}
					if u.jsBool(`document.querySelector("[data-group-fold]").getBoundingClientRect().right > document.documentElement.clientWidth + 1`) {
						u.Errorf("%v %s, by %s: the fold button leaves the window", view, path, mode)
					}
					u.click("[data-group-fold]")
					u.wait(fmt.Sprint(view, path, " by ", mode, ": folded"), `[...document.querySelectorAll("[data-group]")].every((g) => g.classList.contains("collapsed"))`)
					if got := where(); got != want {
						u.Errorf("%v %s, folded: %s, was %s", view, path, got, want)
					}
					u.click("[data-group-fold]")
				}
				u.nav(func() { u.click(`a[data-group-mode="none"]`) })
			}
		}

		u.js(`document.cookie = "tb_lang=en; path=/"`, nil)

		// a drop into the lane of another value changes the status only and lights the column, not the lane
		u.viewport(1280, 800)
		u.open("/?project=shop&sprint=" + strconv.FormatInt(sp.ID, 10) + "&lanes=cf_platform")
		var lit int
		u.js(fmt.Sprintf(`(() => { const c = document.querySelector(%s), col = document.querySelector('.col[data-lane="o:android"][data-col="review"]'); const dt = new DataTransfer();
			const fire = (el, type) => el.dispatchEvent(new DragEvent(type, {bubbles: true, cancelable: true, dataTransfer: dt}));
			fire(c, "dragstart"); fire(col, "dragover");
			const n = document.querySelectorAll('.col.drop-col[data-col="review"]').length;
			fire(col, "drop"); fire(c, "dragend"); return n; })()`, jsq(cardSel(ids[0]))), &lit)
		if lanes := u.count(".yt-lane"); lit != lanes {
			u.Errorf("%d cells lit, %d lanes", lit, lanes)
		}
		u.waitToast("State changed", false)
		var got struct {
			Status string
			Fields map[string]json.RawMessage
		}
		u.api("GET", "/api/v1/issues/"+strconv.FormatInt(ids[0], 10), nil, &got)
		if got.Status != "review" || string(got.Fields["cf_platform"]) != `"web"` {
			u.Errorf("after the drop: %s %s", got.Status, got.Fields["cf_platform"])
		}
		u.wait("the card is back in its lane", fmt.Sprintf(`!!document.querySelector('.col[data-lane="o:web"][data-col="review"] article.card[data-id="%d"]')`, ids[0]))

		if dir := shotDir(); dir != "" {
			for _, lang := range []string{"en", "ru"} {
				u.js(`document.cookie = "tb_lang=`+lang+`; path=/"`, nil)
				for name, path := range map[string]string{"board": "/?project=shop&sprint=&lanes=cf_platform", "backlog": "/backlog?project=shop&group=cf_platform"} {
					for device, w := range map[string]int{"computer": 1280, "phone": 390} {
						u.viewport(w, 800)
						u.open(path)
						u.shot(filepath.Join(dir, name+"-"+device+"-"+lang+".png"), w)
					}
				}
				u.viewport(1280, 800)
				u.open("/?project=shop&sprint=&lanes=cf_platform")
				u.click(".grp-own > summary")
				u.shot(filepath.Join(dir, "menu-"+lang+".png"), 1280)
			}
		}
	})
}
