//go:build ui

package web

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

// Screenshots with QF_SHOTS.
func TestBrowserQuickFilters(t *testing.T) {
	uiTest(t, func(u *U) {
		u.login()
		u.project("shop", "Online shop")
		// With a sprint the header takes two lines, as on a working board.
		sp := u.sprint("shop", "Sprint 12", map[string]any{"start_date": "2026-12-21", "end_date": "2027-01-04", "author": "seed"})
		for _, x := range []struct{ title, typ, prio, status string }{
			{"Checkout button does nothing", "bug", "P0", "in_progress"},
			{"Draw the empty basket", "task", "P2", "in_progress"},
			{"Search finds nothing by article", "bug", "P2", "ready"},
			{"Send the receipt by mail", "story", "P1", "ready"},
		} {
			u.task("shop", x.title, map[string]any{"type": x.typ, "priority": x.prio, "status": x.status, "sprint": "Sprint 12", "estimate": 3})
		}
		u.startSprint(sp.ID)
		const board = "/?project=shop"
		shots := os.Getenv("QF_SHOTS")
		shot := func(name string, w, h int) {
			if shots == "" {
				return
			}
			os.MkdirAll(shots, 0o755)
			for _, theme := range []string{"light", "dark"} {
				u.dark(theme == "dark")
				u.viewport(w, h)
				u.shot(filepath.Join(shots, name+"-"+theme+".png"), w)
				u.viewport(w, h)
			}
			u.dark(false)
		}
		top := func() (with, without, side int) {
			with = u.jsInt(`Math.round(document.querySelector(".yt-wrap").getBoundingClientRect().top)`)
			without = u.jsInt(`(() => { const q = [document.querySelector(".fq")]; q.forEach((e) => e.style.display = "none"); const y = Math.round(document.querySelector(".yt-wrap").getBoundingClientRect().top); q.forEach((e) => e.style.display = ""); return y; })()`)
			side = u.jsInt(`document.documentElement.scrollWidth - document.documentElement.clientWidth`)
			return
		}
		item := func(name string) string {
			return `[...document.querySelectorAll("[data-qf-id]")].find((b) => b.textContent.trim() === ` + jsq(name) + `)`
		}
		// Unpinned buttons live in the "Filters" popup.
		press := func(name string) {
			u.js(`(() => { const b = `+item(name)+`; const d = b.closest("details"); if (d) d.open = true; b.focus(); b.click(); })()`, nil)
		}
		cards := func(n string) string { return `document.querySelectorAll(".board .card").length === ` + n }

		u.viewport(1280, 720)
		u.open(board)
		u.Logf("ряд: %s", u.jsStr(`[...document.querySelectorAll(".yt-bhead > *, .yt-bform > *")].map((e) => e.className + " " + Math.round(e.getBoundingClientRect().width) + "@" + Math.round(e.getBoundingClientRect().top)).join("; ")`))
		if with, without, side := top(); with-without > 4 || side > 0 {
			t.Errorf("1280x720: колонки %d, без ряда %d, вбок %d", with, without, side)
		}
		if !u.jsBool(`(() => { const f = document.querySelector(".fq"), r = f.getBoundingClientRect(); const mid = (s) => { const b = document.querySelector(s).getBoundingClientRect(); return b.top + b.height / 2; }; return r.height < 40 && r.width > 260 && [".yt-sprint", ".grp-tools", ".yt-size"].every((s) => Math.abs(mid(s) - mid(".fq")) < 4) && r.left > document.querySelector(".yt-sprint").getBoundingClientRect().right && r.right < document.querySelector(".grp-tools").getBoundingClientRect().left && [".yt-filters", "input[name=jql]"].every((s) => f.querySelector(s).checkVisibility()); })()`) {
			t.Error("1280x720: the query does not stand between the sprint and the grouping in one line")
		}
		shot("board-1280", 1280, 720)
		// Russian labels are longer.
		u.js(`document.cookie = "`+langCookie+`=ru; path=/"`, nil)
		u.open(board)
		if with, without, side := top(); with-without > 4 || side > 0 {
			t.Errorf("1280x720 ru: колонки %d, без ряда %d, вбок %d", with, without, side)
		}
		shot("board-ru-1280", 1280, 720)
		u.js(`document.cookie = "`+langCookie+`=en; path=/"`, nil)
		u.viewport(1280, 720)
		u.open(board)

		press("Bugs")
		u.wait("только баги", cards("2"))
		u.wait("адрес", `location.search.includes("qf=") && `+item("Bugs")+`.getAttribute("aria-pressed") === "true"`)
		u.wait("фокус на фильтре", `document.activeElement === `+item("Bugs"))
		u.wait("объявлено", `[...document.querySelectorAll('.vh[role="status"]')].some((e) => e.textContent === "2 cards")`)
		u.Logf("ряд: %s", u.jsStr(`[...document.querySelectorAll(".yt-bhead > *, .yt-bform > *")].map((e) => e.className + " " + Math.round(e.getBoundingClientRect().width) + "@" + Math.round(e.getBoundingClientRect().top)).join("; ")`))
		u.task("shop", "Fresh card from another tab", map[string]any{"type": "bug", "status": "ready", "sprint": "Sprint 12"})
		// An open popup holds back the refresh; after closing the board is redrawn and focus stays.
		u.key("Escape")
		u.wait("фокус переживает обновление доски", cards("3")+` && document.activeElement === document.querySelector(".yt-filters > summary")`)
		press("P0-P1")
		u.wait("И", cards("1"))
		u.open(u.jsStr(`location.pathname + location.search`))
		u.wait("переживает обновление", cards("1"))
		if !u.jsBool(`[...document.querySelectorAll(".board .colh:not(.collapsed) .colh-t")].every((e) => e.getBoundingClientRect().width > 30)`) {
			t.Error("название колонки выдавлено счётчиком")
		}
		shot("on-1280", 1280, 720)
		press("Only my issues")
		u.wait("ничего", cards("0"))
		u.wait("сказано", `!!document.querySelector(".qf-empty button[data-qf-reset]")`)
		shot("empty-1280", 1280, 720)
		u.clickJS(".qf-empty button[data-qf-reset]")
		u.wait("сброшено", cards("5")+` && !location.search.includes("qf=")`)

		// A filter from the popup is named beside the sprint and counted on "Filters".
		press("Bugs")
		u.wait("баги", cards("3"))
		chips := `[...document.querySelectorAll(".f-chip")].map((e) => e.textContent.trim()).join(",")`
		u.wait("chip", `(`+chips+`) === "Bugs" && document.querySelector("[data-qf-toggle] .vh").textContent.startsWith("1")`)
		u.key("Escape")
		u.wait("closed, focus on Filters", `!document.querySelector(".yt-filters").open && document.activeElement === document.querySelector("[data-qf-toggle]")`)
		u.wait("still named", `(`+chips+`) === "Bugs" && document.querySelector(".f-chip").checkVisibility()`)
		u.nav(func() { u.click(".f-chip") })
		u.wait("cleared", cards("5")+` && !location.search.includes("qf=") && !document.querySelector(".f-chip")`)

		// Ready-made filters are in the popup too, and named beside it while on.
		press("Only my issues")
		u.wait("mine is on", cards("0")+` && (`+chips+`) === "Only my issues"`)
		press("Only my issues")
		u.wait("mine is off", cards("5")+` && !document.querySelector(".f-chip")`)
		u.key("Escape")

		// Every other way of narrowing is named too, and each can be removed.
		u.open(board + "&type=bug&blocked=1&jql=" + url.QueryEscape("priority = P0"))
		u.wait("all named", `(`+chips+`) === "Bug,Blocked" && document.querySelector("[data-qf-toggle] .vh").textContent.startsWith("2")`)
		u.wait("the query is in its field, in sight", `(() => { const i = document.querySelector("input[name=jql]"); return i.value === "priority = P0" && i.checkVisibility() && !i.closest("details"); })()`)
		u.nav(func() { u.click(`.fq a.x`) })
		u.wait("jql removed", `(`+chips+`) === "Bug,Blocked" && !location.search.includes("jql=")`)

		// phone
		u.viewport(390, 844)
		u.open(board)
		if _, _, side := top(); side > 0 {
			t.Errorf("390: вбок %d", side)
		}
		if !u.jsBool(`[...document.querySelectorAll(".yt-size > button")].every((b) => b.checkVisibility() && b.getBoundingClientRect().width >= 38)`) {
			t.Error("390: the size buttons are too narrow for a finger")
		}
		shot("board-390", 390, 844)
		for _, x := range []struct {
			lang string
			w    int
		}{{"ru", 390}, {"en", 360}, {"ru", 360}} {
			u.js(`document.cookie = "`+langCookie+`=`+x.lang+`; path=/"`, nil)
			u.viewport(x.w, 844)
			u.open(board)
			if _, _, side := top(); side > 0 {
				t.Errorf("%d %s: вбок %d", x.w, x.lang, side)
			}
			u.click(".yt-filters > summary")
			u.wait("the labels of the popup fit", `[...document.querySelectorAll(".yt-filters-box label")].every((e) => e.scrollWidth <= e.clientWidth + 1 && e.getBoundingClientRect().right <= innerWidth)`)
			u.wait("the popup fits", `(() => { const r = document.querySelector(".yt-filters-box").getBoundingClientRect(); return r.width > 0 && r.left >= 0 && r.right <= innerWidth; })()`)
		}
		shot("open-390", 390, 844)
		u.js(`document.cookie = "`+langCookie+`=en; path=/"`, nil)

		// Settings: field error, add, order, delete.
		u.viewport(1280, 720)
		u.open("/settings/projects/shop#quick")
		names := `[...document.querySelectorAll("[data-quick-id]")].map((r) => r.dataset.name).join(",")`
		u.click("[data-quick-new]")
		u.fill(`#dlg-quick input[name=name]`, "Stories")
		u.fill(`#dlg-quick textarea[name=jql]`, "tipe = story")
		u.clickJS("#dlg-quick button.primary")
		u.wait("ошибка у поля", `!!document.querySelector("#dlg-quick .jql-err:not([hidden])")`)
		shot("settings-error", 1280, 720)
		u.fill(`#dlg-quick textarea[name=jql]`, "type = story")
		u.clickJS("#dlg-quick button.primary")
		u.wait("добавлен", `(`+names+`) === "Bugs,Blocked,P0-P1,Stories"`)
		u.clickJS(`[data-quick-id]:last-of-type [data-quick-up]`)
		u.wait("переставлен", `(`+names+`) === "Bugs,Blocked,Stories,P0-P1"`)
		shot("settings", 1280, 720)
		u.clickJS(`[data-quick-id][data-name="Stories"] [data-quick-delete]`)
		u.wait("удалён", `(`+names+`) === "Bugs,Blocked,P0-P1"`)
	})
}

// With Russian examples the row fits on the line with swimlanes, on and off.
func TestBrowserQuickFiltersRussian(t *testing.T) {
	uiTest(t, func(u *U) {
		u.login()
		u.project("shop", "Интернет-магазин")
		var list struct{ Items []struct{ ID int64 } }
		u.api("GET", "/api/v1/quick-filters?project=shop", nil, &list)
		for i, name := range []string{"Баги", "Заблокированные", "P0-P1"} {
			u.api("PATCH", fmt.Sprintf("/api/v1/quick-filters/%d", list.Items[i].ID), map[string]any{"name": name, "author": "seed"}, nil)
		}
		sp := u.sprint("shop", "Спринт 12", map[string]any{"start_date": "2026-12-21", "end_date": "2027-01-04", "author": "seed"})
		u.task("shop", "Не открывается корзина", map[string]any{"type": "bug", "priority": "P0", "status": "in_progress", "sprint": "Спринт 12"})
		u.startSprint(sp.ID)
		u.js(`document.cookie = "`+langCookie+`=ru; path=/"`, nil)
		u.viewport(1280, 720)
		on := fmt.Sprintf("%d,%d", list.Items[0].ID, list.Items[2].ID)
		for _, x := range []struct{ name, qf, count string }{{"выключены", "", ""}, {"включены", on, "2"}, {"все", "mine,recent," + on, "4"}} {
			u.open("/?project=shop&qf=" + x.qf)
			got := u.jsStr(`(() => {
				const mid = (e) => { const r = e.getBoundingClientRect(); return r.top + r.height / 2; };
				const items = [...document.querySelectorAll(".fq-in > details > summary, .fq .f-chip, .fq > input[name=jql]")].filter((e) => e.checkVisibility());
				const spread = Math.round(Math.max(...items.map(mid)) - Math.min(...items.map(mid)));
				const side = document.documentElement.scrollWidth - document.documentElement.clientWidth;
				const query = document.querySelector(".fq > input[name=jql]").clientWidth;
				const count = document.querySelector("[data-qf-toggle] .badge")?.textContent || "";
				return count === ` + jsq(x.count) + ` && items.length >= 2 && query >= 90 && side <= 0 && spread < 8 ? "ok" : JSON.stringify({items: items.length, count, query, side, spread});
			})()`)
			if got != "ok" {
				t.Errorf("1280x720 ru, %s: %s", x.name, got)
			}
			if shots := os.Getenv("QF_SHOTS"); shots != "" && x.qf == on {
				os.MkdirAll(shots, 0o755)
				u.shot(filepath.Join(shots, "on-ru-1280-light.png"), 1280)
			}
		}
	})
}

// A click on markup of the previous refresh keeps what was already chosen.
func TestBrowserQuickFiltersFastClicks(t *testing.T) {
	uiTest(t, func(u *U) {
		u.login()
		u.project("shop", "Online shop")
		u.task("shop", "a bug", map[string]any{"type": "bug", "priority": "P0", "status": "in_progress"})
		u.task("shop", "a story", map[string]any{"type": "story", "priority": "P2", "status": "in_progress"})
		u.open("/?project=shop&sprint=")
		u.wait("обе карточки", `document.querySelectorAll(".board .card").length === 2`)
		u.js(`(() => { const f = window.fetch; window.fetch = async (...a) => { const r = await f(...a); await new Promise((ok) => setTimeout(ok, 700)); return r; }; })()`, nil)
		item := func(name string) string {
			return `[...document.querySelectorAll("[data-qf-id]")].find((b) => b.textContent.trim() === ` + jsq(name) + `)`
		}
		u.js(item("Bugs")+`.click()`, nil)
		u.js(item("P0-P1")+`.click()`, nil)
		// The first refresh has applied: the markup shows one "Bugs" pressed, the address two.
		u.wait("разметка отстала", `document.querySelectorAll(".board .card").length === 1 && `+item("P0-P1")+`.getAttribute("aria-pressed") === "false"`)
		u.js(item("Blocked")+`.click()`, nil)
		u.wait("все три в адресе", `new URLSearchParams(location.search).get("qf").split(",").length === 3`)
	})
}
