//go:build ui

package web

import (
	"strings"
	"testing"
)

const rowHeights = `[...document.querySelectorAll("li.row")].map((r) => Math.round(r.getBoundingClientRect().height)).join()`

func TestBrowserBacklogOneLine(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("bl", "Велосипедный прокат у старого вокзала")
		cur := u.sprint("bl", "Спринт цапли", nil)
		u.startSprint(cur.ID)
		long := u.task("bl", strings.Repeat("Очень длинное название задачи без переносов ", 4), map[string]any{
			"tags": []string{"первая-метка", "вторая", "третья"}, "create_labels": true, "priority": "P2", "estimate": 13})
		u.task("bl", "Short", map[string]any{"priority": "P0"})
		u.login()
		u.viewport(1280, 800)
		u.js(`document.cookie = "tb_lang=ru; path=/"`, nil)
		u.open("/backlog?project=bl")
		row := `li.row[data-id="` + id(long.ID) + `"] `
		if got := u.jsStr(rowHeights); !u.jsBool(`Math.max(...[...document.querySelectorAll("li.row")].map((r) => r.getBoundingClientRect().height)) <= 44`) {
			u.Errorf("строка не в одну линию: %s", got)
		}
		if u.jsBool(`document.documentElement.scrollWidth > innerWidth`) {
			u.Errorf("горизонтальная прокрутка")
		}
		if got := u.text(row + ".bl-tags .bl-more-tags"); got != "+2" || u.count(row+".tag") != 1 {
			u.Errorf("метки: %q, в виду %d", got, u.count(row+".tag"))
		}
		if u.count(row+".prio") != 0 || u.count("li.row .prio.p0") != 1 {
			u.Errorf("приоритет в строке только P0 и P1")
		}
		// the panel with filters and sums is one press away, a filter in the address opens it
		if !u.seen("#bl-filters select[name=priority]") {
			u.Errorf("фильтр в адресе, а панель закрыта")
		}
		u.open("/backlog")
		if u.seen("#bl-filters") {
			u.Errorf("панель фильтров открыта без фильтра")
		}
		if !u.seen(`.bl-bar [data-group-mode=epic]`) {
			u.Errorf("grouping is not in sight")
		}
		u.click("[data-panel-toggle=bl-filters]")
		u.wait("панель", `!document.querySelector("#bl-filters").hidden`)
		u.patch(long.ID, map[string]any{"title": "Переименована"})
		u.wait("перечитано", `[...document.querySelectorAll("li.row .title")].some((a) => a.textContent === "Переименована")`)
		if !u.seen("#bl-filters") {
			u.Errorf("панель закрылась при обновлении")
		}
		// the sprint buttons come into sight with the focus of the row
		u.js(`document.querySelector(`+jsq(row+".title")+`).focus()`, nil)
		u.wait("кнопки спринта", `getComputedStyle(document.querySelector(`+jsq(row+".sprint-pick")+`)).opacity === "1"`)

		u.viewport(390, 844)
		u.open("/backlog?project=bl")
		if u.jsBool(`document.documentElement.scrollWidth > innerWidth`) {
			u.Errorf("телефон: горизонтальная прокрутка")
		}
		if u.seen(row + ".sprint-pick") {
			u.Errorf("телефон: кнопки спринта в виду")
		}
		u.click(row + "[data-row-more]")
		u.wait("действия строки", `document.querySelector(`+jsq(row+".sprint-pick")+`).getClientRects().length > 0`)
	})
}
