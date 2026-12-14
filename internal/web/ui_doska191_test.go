//go:build ui

package web

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
)

func TestBrowserClosedSprintsDOSKA191(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.project("beta", "Бета")
		sp := u.sprint("alpha", "Спринт 1", map[string]any{"goal": "Выпустить поиск"})
		var done []*service.TaskDTO
		for _, tt := range []struct{ project, title, kind string }{
			{"alpha", "Починить Кириллицу в поиске", "task"}, {"alpha", "Падает экспорт", "bug"},
			{"beta", "Чужой проект", "task"}, {"alpha", "Хвост спринта", "task"},
		} {
			tk := u.task(tt.project, tt.title, map[string]any{"sprint": "Спринт 1", "estimate": 3, "type": tt.kind})
			if tt.title != "Хвост спринта" {
				done = append(done, tk)
			}
		}
		u.startSprint(sp.ID)
		for _, tk := range done {
			u.patch(tk.ID, map[string]any{"status": "done"})
		}
		u.api("POST", fmt.Sprintf("/api/sprints/%d/complete", sp.ID), map[string]any{"move_to": "new"}, nil)
		cont := sprintNames(u)["Спринт 1 (continued)"]
		u.startSprint(cont.ID)
		u.api("POST", fmt.Sprintf("/api/sprints/%d/complete", cont.ID), map[string]any{"move_to": "backlog"}, nil)
		u.login()
		u.js(`document.cookie = "tb_lang=ru; path=/"`, nil)

		// Список: блок закрытых, поиск по задаче раскрывает находку.
		u.open("/sprints")
		u.click("details.closed-sprints > summary")
		u.fill(`.closed-search input[name=cq]`, "КИРИЛЛИЦУ")
		u.nav(func() { u.key("Enter") })
		if got := u.jsStr(`location.search`); got == "" {
			t.Fatal("поиск не попал в адрес")
		}
		u.wait("находка", `document.querySelector("details.closed-sprints[open] tr.hits") !== null`)
		if u.count(`details.closed-sprints tr[data-sprint]`) != 1 {
			t.Fatal("в результатах не один спринт")
		}
		u.fill(`.closed-search input[name=cq]`, "нет такого")
		u.nav(func() { u.key("Enter") })
		u.wait("пусто", `document.querySelector("details.closed-sprints").textContent.includes("Ничего не найдено")`)

		// Страница спринта: переход по названию, группы, состав.
		u.open("/sprints")
		u.click("details.closed-sprints > summary")
		u.nav(func() { u.click(fmt.Sprintf(`a[href="/sprints/%d"]`, sp.ID)) })
		u.wait("страница", `document.querySelector("article.sprint.closed") !== null`)
		if n := u.count(`details[data-hist=done] li.srow`); n != 3 {
			t.Fatalf("сделано: %d строк", n)
		}
		if n := u.count(`details[data-hist=undone] li.srow`); n != 1 {
			t.Fatalf("не сделано: %d строк", n)
		}
		if !u.jsBool(`document.querySelector("details[data-hist=undone] .where").textContent.includes("сейчас:")`) {
			t.Error("у хвоста нет «где сейчас»")
		}

		// Отбор живёт в адресе, «Назад» возвращает прежнее.
		u.fill(`.hist-bar input[name=iq]`, "экспорт")
		u.nav(func() { u.key("Enter") })
		u.wait("отбор", `document.querySelectorAll("li.srow").length === 1`)
		if u.jsStr(`new URL(location.href).searchParams.get("iq")`) != "экспорт" {
			t.Fatal("запрос не в адресе")
		}
		u.nav(func() { u.js(`history.back()`, nil) })
		u.wait("все строки", `document.querySelectorAll("li.srow").length === 4`)

		// «Раньше / Позже» несут отбор целиком: после шага адрес и список те же.
		u.open(fmt.Sprintf("/sprints/%d?type=bug&assignee=none", cont.ID))
		u.nav(func() { u.click("a[rel=prev]") })
		if u.url() != fmt.Sprintf("/sprints/%d?assignee=none&type=bug", sp.ID) {
			t.Fatalf("шаг «Раньше» потерял отбор: %s", u.url())
		}
		u.wait("отобранное", `document.querySelectorAll("details[data-hist=done] li.srow").length === 1`)

		// Фильтр проекта и сброс.
		u.open(fmt.Sprintf("/sprints/%d", sp.ID))
		u.setValue(`select[name=project]`, "beta")
		u.wait("проект", `document.querySelectorAll("li.srow").length === 1`)
		// После «Назад» фильтр показывает то же, что адрес и список. Выбор с клавиатуры: скриптовый браузер не запоминает.
		u.open(fmt.Sprintf("/sprints/%d", sp.ID))
		u.js(`document.querySelector(".hist-bar select[name=project]").focus()`, nil)
		u.nav(func() { u.key("ArrowDown") })
		u.wait("отбор с клавиатуры", `new URL(location.href).searchParams.get("project") !== null`)
		u.nav(func() { u.js(`history.back()`, nil) })
		u.wait("список без отбора", `document.querySelectorAll("li.srow").length === 4`)
		time.Sleep(300 * time.Millisecond) // браузер возвращает значения полей после загрузки
		if v := u.jsStr(`document.querySelector(".hist-bar select[name=project]").value`); v != "" {
			t.Errorf("после «Назад» в фильтре %q, а список без отбора", v)
		}
		u.setValue(`select[name=project]`, "beta")
		u.wait("снова проект", `document.querySelectorAll("li.srow").length === 1`)
		u.nav(func() { u.click(".hist-bar .filters a.backlog-link") })
		u.wait("сброшено", `document.querySelectorAll("li.srow").length === 4`)

		// Клавиатура: поле поиска достижимо Tab-ом и берёт фокус.
		u.js(`document.querySelector(".hist-nav select").focus()`, nil)
		for i := 0; i < 4 && !u.jsBool(`document.activeElement.matches(".hist-bar input[name=iq]")`); i++ {
			u.key("Tab")
		}
		if !u.jsBool(`document.activeElement.matches(".hist-bar input[name=iq]")`) {
			t.Errorf("Tab не привёл в поиск: %s", u.jsStr(`document.activeElement.outerHTML.slice(0, 80)`))
		}

		// 390 px: ни список, ни страница не шире экрана.
		u.viewport(390, 800)
		for _, path := range []string{"/sprints?cq=%D0%BA%D0%B8%D1%80%D0%B8%D0%BB%D0%BB%D0%B8%D1%86%D1%83", fmt.Sprintf("/sprints/%d", sp.ID)} {
			u.open(path)
			u.wait("рисунок", `document.querySelector("details.closed-sprints, article.sprint.closed") !== null`)
			if !u.jsBool(`document.documentElement.scrollWidth <= document.documentElement.clientWidth`) {
				t.Errorf("%s: страница шире экрана: %d > %d", path, u.jsInt(`document.documentElement.scrollWidth`), u.jsInt(`window.innerWidth`))
			}
		}
	})
}

// Снимки списка и страницы спринта: ru, светлая и тёмная, 1100 и 390. Только с DOSKA191_SHOTS=каталог.
func TestBrowserClosedSprintsShotsDOSKA191(t *testing.T) {
	dir := os.Getenv("DOSKA191_SHOTS")
	if dir == "" {
		t.Skip("DOSKA191_SHOTS не задан")
	}
	os.MkdirAll(dir, 0o755)
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.project("beta", "Бета")
		sp := u.sprint("alpha", "Спринт 1", map[string]any{"goal": "Выпустить поиск"})
		var done []*service.TaskDTO
		for i, tt := range []struct{ project, title, kind, who string }{
			{"alpha", "Починить Кириллицу в поиске", "task", "claude-dev"}, {"alpha", "Падает экспорт отчёта", "bug", "claude-qa"},
			{"beta", "Страница настроек проекта", "story", ""}, {"alpha", "Хвост спринта", "task", "claude-dev"}, {"alpha", "Тема оформления", "task", ""},
		} {
			tk := u.task(tt.project, tt.title, map[string]any{"sprint": "Спринт 1", "estimate": []int{1, 2, 3, 5, 8}[i], "type": tt.kind, "assignee": tt.who})
			if i < 3 {
				done = append(done, tk)
			}
		}
		u.startSprint(sp.ID)
		for _, tk := range done {
			u.patch(tk.ID, map[string]any{"status": "done"})
		}
		u.api("POST", fmt.Sprintf("/api/sprints/%d/complete", sp.ID), map[string]any{"move_to": "new"}, nil)
		cont := sprintNames(u)["Спринт 1 (continued)"]
		u.startSprint(cont.ID)
		u.api("POST", fmt.Sprintf("/api/sprints/%d/complete", cont.ID), map[string]any{"move_to": "backlog"}, nil)
		u.login()
		u.js(`document.cookie = "tb_lang=ru; path=/"`, nil)
		for _, mode := range []struct {
			dark bool
			w    int
			name string
		}{{false, 1200, "light"}, {true, 1200, "dark"}, {false, 390, "mobile"}, {true, 390, "mobile-dark"}} {
			u.viewport(mode.w, 900)
			u.dark(mode.dark)
			u.open("/sprints?cq=%D0%BF%D0%BE%D0%B8%D1%81%D0%BA")
			u.wait("список", `document.querySelector("details.closed-sprints[open] tr.hits") !== null`)
			u.shot(filepath.Join(dir, "list-"+mode.name+".png"), mode.w)
			u.open(fmt.Sprintf("/sprints/%d", sp.ID))
			u.wait("страница", `document.querySelector("article.sprint.closed") !== null`)
			u.shot(filepath.Join(dir, "sprint-"+mode.name+".png"), mode.w)
			u.open(fmt.Sprintf("/sprints/%d?type=bug", sp.ID))
			u.wait("отбор", `document.querySelector("[data-hist-shown]") !== null`)
			u.shot(filepath.Join(dir, "sprint-filtered-"+mode.name+".png"), mode.w)
		}
	})
}
