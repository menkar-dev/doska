//go:build ui

package main

import (
	"fmt"
	"strings"
	"testing"
)

func init() {
	keyDefs["Shift+X"] = struct {
		key, code, text string
		vk, mod         int
	}{"X", "KeyX", "X", 88, 8}
}

// DOSKA-66 list_select_range: список задач — таблица. Сортировка по заголовку
// переписывает ORDER BY, флажок и Shift-щелчок выбирают диапазон, x и Shift+X —
// то же с клавиатуры, панель выбора считает задачи и SP и действует на выбранных;
// вид (List) переживает автообновление.
func TestBrowserListSelectRangeDOSKA66(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("ls", "Lists")
		a := u.task("ls", "Alpha", map[string]any{"priority": "P2", "estimate": 3, "assignee": "zed"})
		b := u.task("ls", "Bravo", map[string]any{"priority": "P0", "estimate": 5})
		c := u.task("ls", "Charlie", map[string]any{"priority": "P1", "estimate": 2, "assignee": "amy"})
		d := u.task("ls", "Delta", map[string]any{"priority": "P3"})
		e := u.task("ls", "Echo", map[string]any{"priority": "P1", "estimate": 1})
		u.login()
		u.viewport(1440, 900)
		u.open("/search?jql=" + "project+%3D+ls+ORDER+BY+title")
		u.wait("таблица", `document.querySelectorAll("table.yt-tbl tbody tr.yt-row").length === 5`)

		titles := func() string {
			return u.jsStr(`[...document.querySelectorAll("table.yt-tbl tbody tr.yt-row td.c-summary a.stitle")].map((a) => a.textContent).join(",")`)
		}
		if got := titles(); got != "Alpha,Bravo,Charlie,Delta,Echo" {
			u.Errorf("порядок по названию: %s", got)
		}
		// Столбцы §4.3: флажок, ID, Summary, State, Priority, Assignee, SP, Updated.
		if got := u.jsStr(`[...document.querySelectorAll("table.yt-tbl thead th")].map((th) => th.textContent.trim()).join("|")`); got != "|ID|Summary ↑|State|Priority|Assignee|SP|Updated" {
			u.Errorf("заголовки: %q", got)
		}
		if got := u.jsStr(`document.querySelector("th.sorted").textContent.trim()`); !strings.HasPrefix(got, "Summary") {
			u.Errorf("сортированный столбец: %q", got)
		}

		// Сортировка по заголовку: Priority — возрастание (P0 первым), второй щелчок — убывание.
		u.nav(func() { u.click(`th.c-priority a`) })
		u.wait("по приоритету", `document.querySelector("th.c-priority.sorted") !== null`)
		if got := titles(); !strings.HasPrefix(got, "Bravo,") || !strings.HasSuffix(got, ",Delta") {
			u.Errorf("по приоритету: %s", got)
		}
		if q := u.jsStr(`new URL(location.href).searchParams.get("jql")`); q != "project = ls ORDER BY priority" {
			u.Errorf("запрос после щелчка: %q", q)
		}
		u.nav(func() { u.click(`th.c-priority a`) })
		u.wait("убывание", `document.querySelector("th.c-priority.sorted[aria-sort=descending]") !== null`)
		if got := titles(); !strings.HasPrefix(got, "Delta,") {
			u.Errorf("по приоритету, убывание: %s", got)
		}
		u.nav(func() { u.click(`th.c-summary a`) })
		u.wait("снова по названию", `document.querySelector("th.c-summary.sorted") !== null`)

		box := func(id int64) string { return fmt.Sprintf(`tr[data-id="%d"] input.pick`, id) }
		n := func() int { return u.jsInt(`document.querySelectorAll("table.yt-tbl input.pick:checked").length`) }
		bar := `document.querySelector("[data-bulk]")`
		if !u.jsBool(bar + ".hidden") {
			u.Errorf("панель выбора видна без выбора")
		}

		// Флажок и Shift-диапазон: Alpha … Delta — четыре, 3+5+2 SP.
		u.click(box(a.ID))
		u.wait("панель", `!`+bar+`.hidden && document.querySelector("[data-bulk-count]").textContent === "1 selected · 3 SP"`)
		u.shiftClick(box(d.ID))
		u.wait("диапазон", `document.querySelector("[data-bulk-count]").textContent === "4 selected · 10 SP"`)
		if got := u.jsBool(`document.querySelector("[data-pick-all]").indeterminate`); !got {
			u.Errorf("«выбрать все» не показывает частичный выбор")
		}
		// Esc снимает выбор и прячет панель.
		u.key("Escape")
		u.wait("Esc", `document.querySelectorAll("table.yt-tbl input.pick:checked").length === 0 && `+bar+`.hidden`)

		// Клавиши: j j — курсор на Bravo, x отмечает; ещё j j, Shift+X — диапазон до Delta.
		u.key("j")
		u.key("j")
		u.key("x")
		u.wait("x", `document.querySelectorAll("table.yt-tbl input.pick:checked").length === 1`)
		if !u.jsBool(`document.querySelector(` + jsq(box(b.ID)) + `).checked`) {
			u.Errorf("x отметил не строку под курсором")
		}
		u.key("j")
		u.key("j")
		u.key("Shift+X")
		u.wait("Shift+X", `document.querySelectorAll("table.yt-tbl input.pick:checked").length === 3`)
		u.key("x")
		u.wait("x снял", `document.querySelectorAll("table.yt-tbl input.pick:checked").length === 2`)
		if n() != 2 {
			u.Errorf("после снятия: %d", n())
		}

		// Выбрать все — шапкой.
		u.click(`[data-pick-all]`)
		u.wait("все", `document.querySelectorAll("table.yt-tbl input.pick:checked").length === 5 && document.querySelector("[data-bulk-count]").textContent === "5 selected · 11 SP"`)
		u.click(`[data-pick-all]`)
		u.wait("никого", `document.querySelectorAll("table.yt-tbl input.pick:checked").length === 0`)

		// Панель действует на выбранных: двоих назначаем на владельца.
		u.click(box(c.ID))
		u.click(box(e.ID))
		u.click(`[data-bulk-assign]`)
		u.waitToast("Assigned to you: 2", false)
		for _, tk := range []*Task{c, e} {
			if got := u.get(tk.ID).Assignee; got != owner {
				u.Errorf("%s: исполнитель %q", tk.Title, got)
			}
		}
		if got := u.get(a.ID).Assignee; got != "zed" {
			u.Errorf("невыбранная Alpha изменилась: %q", got)
		}

		// Вид List переживает автообновление; сервер при этом ничего о виде не знает.
		u.wait("выбор снят после обновления", `document.querySelectorAll("table.yt-tbl input.pick:checked").length === 0`)
		u.click(`[data-list-view=list]`)
		u.wait("List", `document.querySelector("table.yt-tbl").dataset.view === "list"`)
		u.click(`[data-list-dens=detailed]`)
		u.wait("Detailed", `document.querySelector("table.yt-tbl").dataset.dens === "detailed"`)
		u.refreshMark()
		u.patch(d.ID, map[string]any{"assignee": "kim"})
		u.waitRefreshed("список после правки")
		if got := u.jsStr(`document.querySelector("table.yt-tbl").dataset.view + "/" + document.querySelector("table.yt-tbl").dataset.dens`); got != "list/detailed" {
			u.Errorf("вид после автообновления: %q", got)
		}
		// Columns: скрыть SP.
		u.click(`.yt-cols > summary`)
		u.click(`[data-list-col=sp]`)
		u.wait("SP скрыт", `getComputedStyle(document.querySelector("td.c-sp")).display === "none"`)
		u.open("/search?jql=project+%3D+ls")
		u.wait("после перезагрузки", `document.querySelector("table.yt-tbl").dataset.view === "list" && getComputedStyle(document.querySelector("td.c-sp")).display === "none"`)

		// Телефон: таблица не ломает страницу вбок.
		u.viewport(390, 800)
		u.open("/search?jql=project+%3D+ls")
		u.wait("телефон", `document.querySelector("table.yt-tbl") !== null`)
		if w := u.jsInt(`document.documentElement.scrollWidth - document.documentElement.clientWidth`); w > 0 {
			u.Errorf("на 390 страница шире экрана на %d px", w)
		}
	})
}
