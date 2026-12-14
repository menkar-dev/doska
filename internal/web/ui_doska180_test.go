//go:build ui

package web

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
)

func (u *U) epicFixture() (e1, e2 *service.TaskDTO, kids []*service.TaskDTO) {
	u.project("grp", "Группы")
	e1 = u.task("grp", "Первый эпик", map[string]any{"type": "epic"})
	e2 = u.task("grp", "Второй эпик", map[string]any{"type": "epic"})
	kids = append(kids,
		u.task("grp", "в первом А", map[string]any{"parent": e1.ID, "estimate": 3}),
		u.task("grp", "в первом Б", map[string]any{"parent": e1.ID, "estimate": 2}),
		u.task("grp", "во втором", map[string]any{"parent": e2.ID, "estimate": 5}),
		u.task("grp", "вне эпиков", nil))
	return
}

func (u *U) visibleRows(sel string) int {
	return u.jsInt(`[...document.querySelectorAll('` + sel + `')].filter((e) => e.offsetParent !== null).length`)
}

// Переключатель группировки в адресе, сворачивание заголовком и «Collapse all» переживают перезагрузку.
func TestBrowserBacklogGroupingDOSKA180(t *testing.T) {
	uiTest(t, func(u *U) {
		e1, _, _ := u.epicFixture()
		u.login()
		u.open("/backlog")
		if n := u.count("[data-group]"); n != 0 {
			u.Errorf("без group= групп быть не должно, их %d", n)
		}
		u.nav(func() { u.click(`a[data-group-mode="epic"]`) })
		if !strings.Contains(u.url(), "group=epic") {
			u.Errorf("выбор не в адресе: %s", u.url())
		}
		if n := u.count("section.grp[data-group]"); n != 3 {
			u.Fatalf("групп %d, ждали 3 (два эпика и «без эпика»)", n)
		}
		if got := u.jsStr(`[...document.querySelectorAll("section.grp")].pop().querySelector(".grp-name").textContent`); got != "No epic" {
			u.Errorf("последняя группа %q, ждали «No epic»", got)
		}
		first := `section.grp[data-group="e` + fmt.Sprint(e1.ID) + `"]`
		if !strings.Contains(u.text(first+" .grp-meta"), "5 SP") {
			u.Errorf("в заголовке нет суммы SP: %q", u.text(first+" .grp-meta"))
		}
		if u.visibleRows(first+" li.row") != 2 {
			u.Errorf("в первой группе должно быть две видимые задачи")
		}
		u.click(first + " .grp-toggle")
		u.wait("группа свёрнута", `document.querySelector('`+first+` .grp-toggle').getAttribute("aria-expanded") === "false"`)
		if u.visibleRows(first+" li.row") != 0 {
			u.Errorf("свёрнутая группа показывает задачи")
		}
		u.open("/backlog?group=epic")
		u.wait("после перезагрузки группа осталась свёрнутой", `document.querySelector('`+first+` .grp-toggle').getAttribute("aria-expanded") === "false"`)
		if u.visibleRows(`section.grp li.row`) != 4 {
			u.Errorf("после перезагрузки видны %d задач, ждали 4 из других групп (задача второго эпика, два эпика и одна без эпика)", u.visibleRows(`section.grp li.row`))
		}
		// одна кнопка: часть групп раскрыта — сворачивает все, все свёрнуты — разворачивает
		u.click(`button[data-group-fold]`)
		u.wait("«Collapse all»", `document.querySelectorAll('section.grp.collapsed').length === 3`)
		u.click(`button[data-group-fold]`)
		u.wait("«Expand all»", `document.querySelectorAll('section.grp.collapsed').length === 0`)
		u.click(`button[data-group-fold]`)
		u.wait("«Collapse all» снова", `document.querySelectorAll('section.grp.collapsed').length === 3`)
		u.open("/backlog?group=epic")
		u.wait("все свёрнуты и после перезагрузки", `document.querySelectorAll('section.grp.collapsed').length === 3`)
		// клавиатура: фокус на кнопке, Enter разворачивает
		u.js(`document.querySelector('`+first+` .grp-toggle').focus()`, nil)
		u.key("Enter")
		u.wait("Enter разворачивает", `!document.querySelector('`+first+`').classList.contains("collapsed")`)
		// режим исполнителя не наследует свёрнутость эпиков, а свёртка в нём не стирает эпики
		epicOff := u.count("section.grp.collapsed")
		u.open("/backlog?group=assignee")
		if n := u.count("section.grp.collapsed"); n != 0 {
			u.Errorf("свёрнутые группы эпиков затронули режим исполнителя: %d", n)
		}
		u.click(`button[data-group-fold]`)
		u.open("/backlog?group=epic")
		if n := u.count("section.grp.collapsed"); n != epicOff {
			u.Errorf("свёртка в режиме исполнителя стёрла эпики: свёрнуто %d, было %d", n, epicOff)
		}
		u.open("/backlog?group=assignee")
		u.nav(func() { u.click(`a[data-group-mode="none"]`) })
		if strings.Contains(u.url(), "group=") || u.count("[data-group]") != 0 {
			u.Errorf("«None» должен убрать группировку: %s", u.url())
		}
	})
}

// Задачи спринта и результаты фильтра группируются так же.
func TestBrowserGroupingSprintAndSearchDOSKA180(t *testing.T) {
	uiTest(t, func(u *U) {
		e1, _, kids := u.epicFixture()
		sp := u.sprint("grp", "Спринт", nil)
		for _, tk := range kids {
			u.patch(tk.ID, map[string]any{"sprint": sp.Name})
		}
		u.login()
		u.open("/sprints?project=grp&group=epic")
		if n := u.count(`article.sprint section.grp[data-group]`); n != 3 {
			u.Errorf("групп в спринте %d, ждали 3", n)
		}
		g := `section.grp[data-group="s` + fmt.Sprint(sp.ID) + `:e` + fmt.Sprint(e1.ID) + `"]`
		u.click(g + " .grp-toggle")
		u.open("/sprints?project=grp&group=epic")
		u.wait("свёрнутость в спринте переживает перезагрузку", `document.querySelector('`+g+`').classList.contains("collapsed")`)
		u.nav(func() { u.click(`a[data-group-mode="status"]`) })
		if n := u.count(`article.sprint section.grp[data-group]`); n < 1 || !strings.Contains(u.url(), "group=status") {
			u.Errorf("группы по статусу: %d, %s", n, u.url())
		}

		q := url.QueryEscape("project = grp ORDER BY key")
		u.open("/search?jql=" + q + "&group=epic")
		if n := u.count(`tbody.grp[data-group]`); n != 3 {
			u.Fatalf("групп в результатах %d, ждали 3", n)
		}
		sg := `tbody.grp[data-group="e` + fmt.Sprint(e1.ID) + `"]`
		u.click(sg + ` input.pick`)
		u.click(sg + " .grp-toggle")
		if u.count(sg+` input.pick:checked`) != 0 {
			u.Errorf("при сворачивании выбор в группе не снят")
		}
		u.click(`input[data-pick-all]`)
		if u.count(sg+` input.pick:checked`) != 0 || u.count(`tbody.grp:not(.collapsed) input.pick:checked`) == 0 {
			u.Errorf("«выбрать все» задело свёрнутую группу или не выбрало видимые")
		}
		u.click(`input[data-pick-all]`)
		if u.visibleRows(sg+" tr.yt-row") != 0 {
			u.Errorf("свёрнутая группа результатов показывает строки")
		}
		u.open("/search?jql=" + q + "&group=epic")
		u.wait("в результатах группа осталась свёрнутой", `document.querySelector('`+sg+`').classList.contains("collapsed")`)
		u.nav(func() { u.click(`a[data-group-mode="none"]`) })
		if u.count("tbody.grp") != 0 || u.count("tr.yt-row") < 4 {
			u.Errorf("без группировки таблица обычная: групп %d, строк %d", u.count("tbody.grp"), u.count("tr.yt-row"))
		}
	})
}
