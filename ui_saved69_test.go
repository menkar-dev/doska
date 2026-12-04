//go:build ui

package main

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
)

// DOSKA-69 saved_search_sidebar: слева от списка — сохранённые фильтры со
// счётчиками (их считает сервер), последние 5 запросов (localStorage), «Save
// search» из строки запроса; на узком экране панель скрыта, а сохранение
// остаётся; по панели можно ходить стрелками.
func TestBrowserSavedSearchSidebarDOSKA69(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("ss", "Saved")
		u.task("ss", "Bug one", map[string]any{"type": "bug"})
		u.task("ss", "Bug two", map[string]any{"type": "bug"})
		u.task("ss", "Plain", nil)
		var f1, f2 SavedFilter
		u.api("POST", "/api/filters", map[string]any{"name": "Bugs", "jql": "project = ss AND type = bug"}, &f1)
		u.api("POST", "/api/filters", map[string]any{"name": "Everything", "jql": "project = ss"}, &f2)

		// Счётчики отдаёт и REST — одним вызовом на все фильтры.
		var list struct {
			Counts map[string]int `json:"counts"`
		}
		u.api("GET", "/api/filters?counts=1", nil, &list)
		if list.Counts[fmt.Sprint(f1.ID)] != 2 || list.Counts[fmt.Sprint(f2.ID)] != 3 {
			u.Errorf("счётчики REST: %v", list.Counts)
		}

		u.login()
		u.viewport(1440, 900)
		u.open("/search")
		u.wait("панель", `document.querySelector("aside.ss-side") !== null && getComputedStyle(document.querySelector("aside.ss-side")).display !== "none"`)
		items := func() string {
			return u.jsStr(`[...document.querySelectorAll("aside.ss-side [data-ss-item]")].map((a) => (a.querySelector(".nm")||{}).textContent + ":" + ((a.querySelector(".c")||{}).textContent || "")).join("|")`)
		}
		if got := items(); !strings.HasPrefix(got, "Bugs:2|Everything:3") {
			u.Errorf("фильтры со счётчиками: %q", got)
		}
		if u.jsStr(`document.querySelector("aside.ss-side .c").getAttribute("aria-label")`) != "2 issues" {
			u.Errorf("aria-label счётчика")
		}
		if u.jsStr(`document.querySelector("aside.ss-side").getAttribute("aria-label")`) != "Saved searches" {
			u.Errorf("aria-label панели")
		}

		// Стрелки по пунктам панели.
		u.js(`document.querySelector("aside.ss-side [data-ss-item]").focus()`, nil)
		u.key("ArrowDown")
		if got := u.jsStr(`document.activeElement.querySelector(".nm").textContent`); got != "Everything" {
			u.Errorf("после ArrowDown в фокусе %q", got)
		}
		u.key("ArrowUp")
		if got := u.jsStr(`document.activeElement.querySelector(".nm").textContent`); got != "Bugs" {
			u.Errorf("после ArrowUp в фокусе %q", got)
		}

		// Выбор фильтра: страница открыта по нему, пункт помечен aria-current.
		u.nav(func() { u.click(`aside.ss-side [data-ss-item]`) })
		u.wait("фильтр открыт", `location.search.includes("filter=") && document.querySelectorAll("tr.yt-row").length === 2`)
		if got := u.jsStr(`document.querySelector("aside.ss-side a[aria-current=page] .nm").textContent`); got != "Bugs" {
			u.Errorf("aria-current: %q", got)
		}

		// Последние запросы: не больше 5, свежий первым, повтор не дублируется, переживают перезагрузку.
		for i := 1; i <= 6; i++ {
			u.open("/search?jql=" + url.QueryEscape(fmt.Sprintf("project = ss AND priority >= %d", i%4)))
		}
		u.open("/search?jql=" + url.QueryEscape("project = ss AND priority >= 2")) // повтор пятого с конца
		u.wait("недавние", `document.querySelectorAll("aside.ss-side [data-ss-recent] a").length > 0`)
		recent := u.jsStr(`[...document.querySelectorAll("aside.ss-side [data-ss-recent] .nm")].map((e) => e.textContent).join("|")`)
		parts := strings.Split(recent, "|")
		if len(parts) != 5 || parts[0] != "project = ss AND priority >= 2" {
			u.Errorf("последние запросы: %q", recent)
		}
		seen := map[string]bool{}
		for _, p := range parts {
			if seen[p] {
				u.Errorf("дубль в последних запросах: %q", recent)
			}
			seen[p] = true
		}
		if n := u.jsInt(`JSON.parse(localStorage.getItem("tb.saved.recent")).length`); n != 5 {
			u.Errorf("в localStorage %d запросов", n)
		}

		// «Save search» из строки: имя, сохранение, переход на фильтр, счётчик в панели.
		u.open("/search?jql=" + url.QueryEscape("project = ss AND type = task"))
		u.wait("кнопка", `document.querySelector("[data-ss-open]") !== null`)
		if !u.jsBool(`document.querySelector("form[data-ss-save]").hidden`) {
			u.Errorf("форма сохранения открыта сразу")
		}
		u.click(`[data-ss-open]`)
		u.wait("форма видна", `!document.querySelector("form[data-ss-save]").hidden && document.activeElement.name === "name"`)
		u.fill(`form[data-ss-save] input[name=name]`, "bugs") // имя занято (без учёта регистра)
		u.click(`form[data-ss-save] button[type=submit]`)
		u.wait("ошибка имени", `document.querySelector("[data-ss-err]").textContent.trim() !== ""`)
		u.key("Escape")
		u.wait("форма закрыта", `document.querySelector("form[data-ss-save]").hidden`)
		u.click(`[data-ss-open]`)
		u.fill(`form[data-ss-save] input[name=name]`, "Plain tasks")
		u.nav(func() { u.click(`form[data-ss-save] button[type=submit]`) })
		u.wait("сохранён", `location.search.includes("filter=") && document.querySelector("aside.ss-side a[aria-current=page] .nm").textContent === "Plain tasks"`)
		if got := items(); !strings.Contains(got, "Plain tasks:1") {
			u.Errorf("новый фильтр в панели: %q", got)
		}

		// Узкий экран: панели нет, а сохранение доступно.
		u.viewport(800, 900)
		u.wait("панель скрыта", `getComputedStyle(document.querySelector("aside.ss-side")).display === "none"`)
		u.click(`[data-ss-open]`)
		u.wait("форма на узком экране", `!document.querySelector("form[data-ss-save]").hidden`)

		// Тёмная тема: цвета панели берутся из переменных, а не зашиты.
		u.viewport(1440, 900)
		light := u.jsStr(`getComputedStyle(document.querySelector("aside.ss-side a.on")).backgroundColor`)
		if err := u.p.call(u.ctx, "Emulation.setEmulatedMedia", map[string]any{
			"features": []map[string]any{{"name": "prefers-color-scheme", "value": "dark"}}}, nil); err != nil {
			u.Fatalf("тема: %v", err)
		}
		dark := u.jsStr(`getComputedStyle(document.querySelector("aside.ss-side a.on")).backgroundColor`)
		if light == dark {
			u.Errorf("тема не влияет на пункт панели: %s", light)
		}
	})
}
