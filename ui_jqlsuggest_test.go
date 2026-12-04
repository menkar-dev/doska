//go:build ui

package main

import (
	"strings"
	"testing"
)

// DOSKA-68 (Y2): подсказка JQL — combobox над строкой запроса. Две проверки из карточки:
// jql_suggest_status_values — значения статуса из процесса с категорией и числом, последним
// пунктом «category = active»; jql_suggest_keyboard — Tab, Enter, Esc, Ctrl+Space, стрелки,
// задержка запросов и ошибка разбора.

func (u *U) jqlSeed() {
	wf := u.ytWorkflow()
	u.projectWithWorkflow("ys", "Suggest", wf)
	u.task("ys", "In work A", map[string]any{"status": "ready"})
	a := u.task("ys", "In work B", map[string]any{"status": "ready"})
	u.patch(a.ID, map[string]any{"status": "in_progress"})
	b := u.task("ys", "Review me", map[string]any{"status": "ready"})
	u.patch(b.ID, map[string]any{"status": "in_progress"})
	u.patch(b.ID, map[string]any{"status": "review"})
	u.login()
}

const jqlPop = `.search-page .jql-pop:not([hidden])`

func TestBrowserJqlSuggestStatusValues(t *testing.T) {
	uiTest(t, func(u *U) {
		u.jqlSeed()
		u.open("/search")
		// Роли и состояния для вспомогательных технологий.
		if got := u.jsStr(`(() => { const i = document.querySelector("#jql"); return [i.getAttribute("role"), i.getAttribute("aria-expanded"), i.getAttribute("aria-autocomplete"), document.getElementById(i.getAttribute("aria-controls")).getAttribute("role")].join(",") })()`); got != "combobox,false,list,listbox" {
			u.Errorf("роли до набора: %s", got)
		}
		u.fill("#jql", "status = ")
		u.wait("список значений", `!!document.querySelector("`+jqlPop+` [role=option]")`)
		txt := u.text(jqlPop)
		for _, want := range []string{"Values for status", "Testing", "Code Review", "active", "Instead of listing values", "category = active"} {
			if !strings.Contains(txt, want) {
				u.Errorf("в подсказке нет %q: %q", want, txt)
			}
		}
		// Число задач рядом с категорией: на ревью одна задача.
		if got := u.jsStr(`[...document.querySelectorAll("` + jqlPop + ` .opt")].find((o) => o.textContent.includes("Code Review")).querySelector(".oh").textContent`); got != "active · 1" {
			u.Errorf("подпись Code Review: %q", got)
		}
		if last := u.jsStr(`(() => { const o = document.querySelectorAll("` + jqlPop + ` [role=option]"); return o[o.length - 1].textContent })()`); !strings.Contains(last, "category = active") {
			u.Errorf("последний пункт: %q", last)
		}
		if u.jsStr(`document.querySelector("#jql").getAttribute("aria-expanded")`) != "true" {
			u.Errorf("aria-expanded не true")
		}
		// aria-activedescendant указывает на подсвеченный пункт.
		if !u.jsBool(`(() => { const i = document.querySelector("#jql"); const o = document.getElementById(i.getAttribute("aria-activedescendant")); return !!o && o.classList.contains("cur") })()`) {
			u.Errorf("aria-activedescendant не ведёт на подсвеченный пункт")
		}
		// Щелчок вставляет значение; пробел в имени — в кавычках, строка не теряется.
		u.js(`(() => { const o = [...document.querySelectorAll("`+jqlPop+` .opt")].find((x) => x.textContent.includes("Code Review")); o.click(); })()`, nil)
		u.wait("вставка", `document.querySelector("#jql").value === 'status = "Code Review" '`)
		// Дальше по грамматике: после значения предлагаются AND/OR/ORDER BY.
		u.wait("продолжение", `!!document.querySelector("`+jqlPop+`") && document.querySelector("`+jqlPop+`").textContent.includes("ORDER BY")`)
	})
}

func TestBrowserJqlSuggestKeyboard(t *testing.T) {
	uiTest(t, func(u *U) {
		u.jqlSeed()
		u.open("/search")
		// Счётчик запросов подсказки: набор подряд не должен слать запрос на каждую букву.
		u.js(`(() => { window.__sg = 0; const f = window.fetch; window.fetch = (...a) => { if (String(a[0]).includes("/api/jql/suggest")) window.__sg++; return f(...a); }; })()`, nil)
		u.click("#jql")
		for _, c := range []string{"s", "t", "a", "t"} {
			u.key(c)
		}
		u.wait("поля по префиксу", `!!document.querySelector("`+jqlPop+` [role=option]")`)
		if n := u.jsInt(`window.__sg`); n < 1 || n > 2 {
			u.Errorf("запросов подсказки на 4 буквы: %d, ждали 1–2 (задержка)", n)
		}
		if v := u.jsStr(`document.querySelector("#jql").value`); v != "stat" {
			u.Fatalf("набрано %q", v)
		}
		// Tab вставляет подсвеченный пункт и не уводит фокус; следом — операторы.
		u.key("Tab")
		u.wait("Tab вставил поле", `document.querySelector("#jql").value.startsWith("status ")`)
		if !u.jsBool(`document.activeElement.id === "jql"`) {
			u.Errorf("фокус ушёл из поля после Tab")
		}
		u.wait("операторы", `!!document.querySelector("`+jqlPop+`") && document.querySelector("`+jqlPop+`").textContent.includes("Operators")`)
		// Esc закрывает подсказку, а не сбрасывает ввод; повторный Esc не мешает странице.
		u.key("Escape")
		u.wait("закрыто", `!document.querySelector("`+jqlPop+`")`)
		if u.jsStr(`document.querySelector("#jql").getAttribute("aria-expanded")`) != "false" {
			u.Errorf("aria-expanded после Esc")
		}
		if v := u.jsStr(`document.querySelector("#jql").value`); !strings.HasPrefix(v, "status ") {
			u.Errorf("Esc стёр ввод: %q", v)
		}
		// Ctrl+Space открывает снова.
		u.key("Ctrl+Space")
		u.wait("Ctrl+Space", `!!document.querySelector("`+jqlPop+` [role=option]")`)
		// Стрелки двигают подсветку (и aria-activedescendant); Enter на выбранном вставляет, а не ищет.
		before := u.jsStr(`document.querySelector("#jql").getAttribute("aria-activedescendant")`)
		u.key("ArrowDown")
		after := u.jsStr(`document.querySelector("#jql").getAttribute("aria-activedescendant")`)
		if before == "" || after == "" || before == after {
			u.Errorf("ArrowDown не сдвинул подсветку: %q -> %q", before, after)
		}
		u.key("ArrowUp")
		if got := u.jsStr(`document.querySelector("#jql").getAttribute("aria-activedescendant")`); got != before {
			u.Errorf("ArrowUp не вернул подсветку: %q != %q", got, before)
		}
		u.key("ArrowDown")
		u.key("Enter")
		if !strings.HasPrefix(u.url(), "/search") || strings.Contains(u.url(), "jql=") {
			u.Errorf("Enter на выбранном пункте отправил форму: %s", u.url())
		}
		u.wait("вставка Enter-ом", `document.querySelector("#jql").value.length > "status ".length`)

		// Без выбора стрелкой Enter — обычный поиск; подсказка закрывается.
		u.fill("#jql", "status = ")
		u.wait("значения", `!!document.querySelector("`+jqlPop+` [role=option]")`)
		u.nav(func() { u.key("Enter") })
		if !strings.Contains(u.url(), "jql=status") {
			u.Errorf("Enter не отправил запрос: %s", u.url())
		}
		if u.count(jqlPop) != 0 {
			u.Errorf("подсказка осталась после отправки")
		}

		// Ошибка разбора: подсвечивается позиция, поле помечено aria-invalid; уйдя из поля, видно.
		u.fill("#jql", "nosuchfield = 1")
		u.wait("ошибка", `!!document.querySelector(".search-page .jql-err:not([hidden]) mark")`)
		if u.jsStr(`document.querySelector("#jql").getAttribute("aria-invalid")`) != "true" {
			u.Errorf("нет aria-invalid")
		}
		if m := u.text(".search-page .jql-err mark"); !strings.Contains(m, "nosuchfield") {
			u.Errorf("подсвечено %q", m)
		}
		// Исправили — ошибка уходит.
		u.fill("#jql", "status != done")
		u.wait("ошибка ушла", `document.querySelector(".search-page .jql-err").hidden`)
	})
}

// Тема и узкий экран: подсказка в обеих темах читаема (фон — панель, а не белый), на 390 px
// не вылезает за окно и страница не едет вбок; то же на доске (фильтр доски и панель бэклога).
func TestBrowserJqlSuggestThemeAndNarrow(t *testing.T) {
	uiTest(t, func(u *U) {
		u.jqlSeed()
		u.open("/search")
		u.viewport(390, 800)
		u.fill("#jql", "status = ")
		u.wait("подсказка", `!!document.querySelector("`+jqlPop+` [role=option]")`)
		if !u.jsBool(`(() => { const r = document.querySelector("` + jqlPop + `").getBoundingClientRect(); return r.left >= 0 && r.right <= innerWidth + 1 })()`) {
			u.Errorf("подсказка вышла за окно 390")
		}
		if u.jsBool(`document.documentElement.scrollWidth > innerWidth + 1`) {
			u.Errorf("страница едет вбок")
		}
		bg := func() string {
			return u.jsStr(`getComputedStyle(document.querySelector("` + jqlPop + `")).backgroundColor`)
		}
		u.dark(false)
		light := bg()
		u.dark(true)
		dark := bg()
		if light == dark {
			u.Errorf("фон подсказки не меняется с темой: %s", light)
		}
		u.dark(false)

		u.viewport(1280, 800)
		for _, sel := range []string{`input[name=jql]`, `input[name=bq]`} {
			// Свежая страница на поле: смена значения и уход фокуса отправляют форму фильтров доски.
			u.open("/?project=ys")
			if u.count(sel+"[data-jql-suggest]") != 1 {
				u.Errorf("%s без подсказки", sel)
				continue
			}
			u.fill(sel, "pri")
			u.wait("подсказка на доске "+sel, `!!document.querySelector(".jql-pop:not([hidden]) [role=option]")`)
			u.key("Escape")
			u.wait("закрыта "+sel, `!document.querySelector(".jql-pop:not([hidden])")`)
		}
	})
}
