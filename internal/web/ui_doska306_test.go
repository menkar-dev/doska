//go:build ui

package web

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// снимки — с QF_SHOTS
func TestBrowserQuickFiltersDOSKA306(t *testing.T) {
	uiTest(t, func(u *U) {
		u.login()
		u.project("shop", "Online shop")
		// со спринтом шапка в две строки, как у рабочей доски
		sp := u.sprint("shop", "Sprint 12", map[string]any{"start_date": "2026-12-21", "end_date": "2027-01-04", "author": "seed"})
		for _, x := range []struct{ title, typ, prio, status string }{
			{"Checkout button does nothing", "bug", "P0", "in_progress"},
			{"Draw the empty basket", "task", "P2", "in_progress"},
			{"Search finds nothing by article", "bug", "P2", "todo"},
			{"Send the receipt by mail", "story", "P1", "todo"},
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
			without = u.jsInt(`(() => { const q = document.querySelector("[data-qf]"); q.style.display = "none"; const y = Math.round(document.querySelector(".yt-wrap").getBoundingClientRect().top); q.style.display = ""; return y; })()`)
			side = u.jsInt(`document.documentElement.scrollWidth - document.documentElement.clientWidth`)
			return
		}
		item := func(name string) string {
			return `[...document.querySelectorAll("[data-qf-id]")].find((b) => b.textContent.trim() === ` + jsq(name) + `)`
		}
		press := func(name string) { u.js(`(() => { const b = `+item(name)+`; b.focus(); b.click(); })()`, nil) }
		cards := func(n string) string { return `document.querySelectorAll(".board .card").length === ` + n }

		u.viewport(1280, 720)
		u.open(board)
		u.Logf("ряд: %s", u.jsStr(`[...document.querySelectorAll(".yt-bhead > *, .yt-bform > *")].map((e) => e.className + " " + Math.round(e.getBoundingClientRect().width) + "@" + Math.round(e.getBoundingClientRect().top)).join("; ")`))
		if with, without, side := top(); with != without || side > 0 {
			t.Errorf("1280x720: колонки %d, без ряда %d, вбок %d", with, without, side)
		}
		shot("board-1280", 1280, 720)
		// русские подписи длиннее
		u.js(`document.cookie = "`+langCookie+`=ru; path=/"`, nil)
		u.open(board)
		if with, without, side := top(); with != without || side > 0 {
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
		u.task("shop", "Fresh card from another tab", map[string]any{"type": "bug", "status": "todo", "sprint": "Sprint 12"})
		u.wait("фокус переживает обновление доски", cards("3")+` && document.activeElement === `+item("Bugs"))
		press("P0-P1")
		u.wait("И", cards("1"))
		u.open(u.jsStr(`location.pathname + location.search`))
		u.wait("переживает обновление", cards("1"))
		if !u.jsBool(`[...document.querySelectorAll(".board .colh .colh-t")].every((e) => e.getBoundingClientRect().width > 30)`) {
			t.Error("название колонки выдавлено счётчиком")
		}
		shot("on-1280", 1280, 720)
		press("Only my issues")
		u.wait("ничего", cards("0"))
		u.wait("сказано", `!!document.querySelector(".qf-empty button[data-qf-reset]")`)
		shot("empty-1280", 1280, 720)
		u.clickJS(".qf-empty button[data-qf-reset]")
		u.wait("сброшено", cards("5")+` && !location.search.includes("qf=")`)

		// свёрнутый ряд: видны «Фильтры» и включённые
		press("Bugs")
		u.wait("баги", cards("3"))
		u.clickJS("[data-qf-toggle]")
		visible := `[...document.querySelectorAll("[data-qf-id]")].filter((b) => b.offsetParent).map((b) => b.textContent.trim()).join(",")`
		u.wait("свёрнуто", `(`+visible+`) === "Bugs" && document.querySelector("[data-qf-toggle]").getAttribute("aria-expanded") === "false"`)
		shot("shut-1280", 1280, 720)
		press("Bugs")
		u.wait("выключен", cards("5"))
		u.wait("фокус на «Фильтры»", `document.activeElement === document.querySelector("[data-qf-toggle]")`)
		u.open(board)
		if u.jsStr(visible) != "" {
			t.Error("свёрнутость не помнится")
		}
		u.clickJS("[data-qf-toggle]")
		if got := u.jsStr(visible); !strings.HasPrefix(got, "Only my issues,Recently updated") {
			t.Errorf("развёрнуто: %q", got)
		}

		// телефон: без выбора свёрнуто и высоты не добавляет
		u.js(`document.cookie = "tb_qf=; path=/; max-age=0"`, nil)
		u.viewport(390, 844)
		u.open(board)
		if with, without, side := top(); u.jsStr(visible) != "" || with != without || side > 0 {
			t.Errorf("390: видны %q, колонки %d, без ряда %d, вбок %d", u.jsStr(visible), with, without, side)
		}
		shot("board-390", 390, 844)
		for _, x := range []struct {
			lang string
			w    int
		}{{"ru", 390}, {"en", 360}, {"en", 390}} {
			u.js(`document.cookie = "`+langCookie+`=`+x.lang+`; path=/"`, nil)
			u.viewport(x.w, 844)
			u.open(board)
			if with, without, side := top(); with != without || side > 0 {
				t.Errorf("%d %s: колонки %d, без ряда %d, вбок %d", x.w, x.lang, with, without, side)
			}
		}
		u.clickJS("[data-qf-toggle]")
		if _, _, side := top(); side > 0 {
			t.Errorf("390 развёрнуто: вбок %d", side)
		}
		shot("open-390", 390, 844)
		u.js(`document.cookie = "tb_qf=; path=/; max-age=0"`, nil)

		// настройки: ошибка у поля, добавить, порядок, удалить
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

// с русскими примерами ряд умещается в строку с «Дорожками», выключенный и включённый
func TestBrowserQuickFiltersRussianDOSKA306(t *testing.T) {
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
		for _, x := range []struct{ name, qf string }{{"выключены", ""}, {"включены", on}, {"все", "mine,recent," + on}} {
			u.open("/?project=shop&qf=" + x.qf)
			got := u.jsStr(`(() => {
				const top = () => Math.round(document.querySelector(".yt-wrap").getBoundingClientRect().top);
				const q = document.querySelector("[data-qf]"), tools = document.querySelector(".yt-bhead .yt-tools");
				const mid = (e) => { const r = e.getBoundingClientRect(); return r.top + r.height / 2; };
				const items = [...q.children, ...tools.querySelectorAll("button, a")].filter((e) => e.offsetParent && e.getBoundingClientRect().width > 1);
				const spread = Math.round(Math.max(...items.map(mid)) - Math.min(...items.map(mid)));
				const with_ = top(); q.style.display = "none"; const without = top(); q.style.display = "";
				const side = document.documentElement.scrollWidth - document.documentElement.clientWidth;
				return with_ === without && side <= 0 && spread < 8 ? "ok" :
					JSON.stringify({columns: with_, hidden: without, side, spread, row: Math.round(q.getBoundingClientRect().width), tools: Math.round(tools.getBoundingClientRect().width)});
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

// щелчок по разметке прошлого обновления не теряет уже выбранное
func TestBrowserQuickFiltersFastClicksDOSKA306(t *testing.T) {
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
		// применилось первое обновление: на разметке нажат один «Bugs», в адресе два
		u.wait("разметка отстала", `document.querySelectorAll(".board .card").length === 1 && `+item("P0-P1")+`.getAttribute("aria-pressed") === "false"`)
		u.js(item("Blocked")+`.click()`, nil)
		u.wait("все три в адресе", `new URLSearchParams(location.search).get("qf").split(",").length === 3`)
	})
}
