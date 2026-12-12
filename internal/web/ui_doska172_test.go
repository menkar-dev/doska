//go:build ui

package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// DOSKA-172 (8): общий диалог ввода — фокус в поле, Esc ничего не меняет, Enter отправляет.
// Диалог ввода (askText): фокус в поле, Esc — без запроса, Enter — подтверждение.
// Вызывается подтверждением удаления проекта с задачами (число задач).
func TestBrowserAskDialogDOSKA172(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("beta", "Бета")
		u.task("beta", "Одна", nil)
		u.login()
		u.open("/settings/projects/beta")
		u.manualDialogs()
		btn := `button[data-act="delete-project"]`

		u.click(btn)
		u.wait("диалог открыт", `document.querySelector("[data-ask]").open`)
		u.wait("фокус в поле", `document.activeElement === document.querySelector("[data-ask] input")`)
		if v := u.jsStr(`document.querySelector("[data-ask] input").value`); v != "" {
			t.Fatalf("поле предзаполнено %q", v)
		}
		u.key("Escape")
		u.wait("диалог закрыт", `!document.querySelector("[data-ask]").open`)
		u.never("запрос после Esc", `document.getElementById("toast").classList.contains("show")`, 600*time.Millisecond)
		if !u.jsBool(`location.pathname === "/settings/projects/beta"`) {
			t.Fatal("Esc удалил проект")
		}

		u.click(btn)
		u.wait("диалог открыт", `document.querySelector("[data-ask]").open`)
		u.fill("[data-ask] input", "1")
		u.key("Enter")
		u.waitToast("Project deleted", false)
		u.wait("проект удалён", `location.pathname !== "/settings/projects/beta" && location.pathname.startsWith("/settings")`)
		if st := u.jsStr(`fetch("/api/projects/beta").then(r => String(r.status))`); st == "200" {
			t.Fatal("проект beta остался")
		}
	})
}

func sprintNames(u *U) map[string]*store.Sprint {
	var r struct {
		Sprints []*store.Sprint `json:"items"`
	}
	u.api("GET", "/api/sprints", nil, &r)
	m := map[string]*store.Sprint{}
	for _, s := range r.Sprints {
		m[s.Name] = s
	}
	return m
}

// DOSKA-172 (1, 2, 7): один диалог «New sprint» на /sprints, при завершении «new», в пикере и в подсказке бэклога.
func TestBrowserSprintDialogEverywhereDOSKA172(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "Задача", map[string]any{"estimate": 2})
		u.login()

		// Бэклог без спринтов: подсказка открывает диалог, имя предзаполнено и обязательно.
		u.open("/backlog?project=alpha")
		u.click("[data-no-sprint-hint] [data-new=sprint]")
		u.wait("диалог", `document.querySelector("#dlg-sprint").open`)
		u.wait("фокус на имени", `document.activeElement === document.querySelector("#dlg-sprint input[name=name]")`)
		if v := u.jsStr(`document.querySelector("#dlg-sprint input[name=name]").value`); v != "Sprint 1" {
			t.Fatalf("имя по умолчанию %q", v)
		}
		u.key("Escape")
		u.wait("закрыт", `!document.querySelector("#dlg-sprint").open`)
		if n := len(sprintNames(u)); n != 0 {
			t.Fatalf("Esc создал спринт: %d", n)
		}
		u.click("[data-no-sprint-hint] [data-new=sprint]")
		u.wait("диалог", `document.querySelector("#dlg-sprint").open`)
		u.fill("#dlg-sprint input[name=name]", "")
		u.key("Enter")
		u.never("создание с пустым именем", `document.getElementById("toast").classList.contains("show")`, 500*time.Millisecond)
		if n := len(sprintNames(u)); n != 0 {
			t.Fatalf("пустое имя создало спринт: %d", n)
		}
		u.fill("#dlg-sprint input[name=name]", "Первый")
		u.key("Enter")
		u.waitToast("Sprint planned", false)
		if sprintNames(u)["Первый"] == nil {
			t.Fatal("спринт не создан")
		}

		// Пикер: «+ New sprint…» создаёт спринт и кладёт в него задачу.
		u.open("/backlog?project=alpha")
		u.click(`button[data-sprint-pick="` + id(tk.ID) + `"]`)
		u.click(".combo .combo-new")
		u.wait("диалог из пикера", `document.querySelector("#dlg-sprint").open`)
		u.fill("#dlg-sprint input[name=name]", "Из пикера")
		u.key("Enter")
		u.wait("задача в новом спринте", `!!document.querySelector('[data-id="`+id(tk.ID)+`"] .sprint-chip, [data-id="`+id(tk.ID)+`"] .sprint-pick')`)
		deadline := time.Now().Add(5 * time.Second)
		for u.get(tk.ID).SprintName != "Из пикера" {
			if time.Now().After(deadline) {
				t.Fatalf("спринт задачи %q", u.get(tk.ID).SprintName)
			}
			time.Sleep(100 * time.Millisecond)
		}

		// Завершение с «new»: диалог с предзаполненным «X (continued)», не создаётся молча.
		sp := sprintNames(u)["Первый"]
		u.task("alpha", "Хвост", map[string]any{"sprint": sp.ID})
		u.startSprint(sp.ID)
		before := len(sprintNames(u))
		u.open("/sprints?project=alpha")
		cf := `form[data-sprint-complete="` + id(sp.ID) + `"] `
		u.setValue(cf+"select[name=move_to]", "new")
		u.click(cf + "button")
		u.wait("диалог продолжения", `document.querySelector("#dlg-sprint").open`)
		if v := u.jsStr(`document.querySelector("#dlg-sprint input[name=name]").value`); v != "Первый (continued)" {
			t.Fatalf("имя продолжения %q", v)
		}
		u.key("Escape")
		u.wait("закрыт", `!document.querySelector("#dlg-sprint").open`)
		if len(sprintNames(u)) != before || u.getSprint(sp.ID).State != "active" {
			t.Fatal("Esc создал спринт или завершил текущий")
		}
		u.click(cf + "button")
		u.wait("диалог продолжения", `document.querySelector("#dlg-sprint").open`)
		u.fill("#dlg-sprint input[name=name]", "Хвост-2")
		u.key("Enter")
		u.waitToast("Sprint completed", false)
		if sprintNames(u)["Хвост-2"] == nil || u.getSprint(sp.ID).State != "closed" {
			t.Fatal("продолжение не создано или спринт не завершён")
		}
	})
}

// DOSKA-172 (4, 5, 6): один диалог «New issue»: фокус на имени, Esc ничего не создаёт, Enter отправляет;
// с карточки родитель и тип предзаданы и скрыты.
func TestBrowserIssueDialogDOSKA172(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		epic := u.task("alpha", "Эпик", map[string]any{"type": "epic"})
		count := func() int {
			var r struct {
				Tasks []store.Task `json:"items"`
			}
			u.api("GET", "/api/tasks?project=alpha", nil, &r)
			return len(r.Tasks)
		}
		u.login()
		u.open("/?project=alpha")
		u.click("#main [data-new=issue]:not([data-parent])")
		u.wait("диалог", `document.querySelector("#dlg-issue").open`)
		u.wait("фокус на имени", `document.activeElement === document.querySelector("#dlg-issue input[name=title]")`)
		u.fill("#dlg-issue input[name=title]", "Не создастся")
		u.key("Escape")
		u.wait("закрыт", `!document.querySelector("#dlg-issue").open`)
		if n := count(); n != 1 {
			t.Fatalf("Esc создал задачу: %d", n)
		}
		u.click("#main [data-new=issue]:not([data-parent])")
		u.wait("диалог", `document.querySelector("#dlg-issue").open`)
		if v := u.jsStr(`document.querySelector("#dlg-issue input[name=title]").value`); v != "" {
			t.Fatalf("форма не очищена: %q", v)
		}
		u.key("n") // не должно ничего печатать мимо поля
		u.fill("#dlg-issue input[name=title]", "Создастся по Enter")
		u.key("Enter")
		u.waitToast("Created", false)
		if n := count(); n != 2 {
			t.Fatalf("после Enter задач %d", n)
		}

		u.open("/browse/" + epic.Handle())
		u.click("#main [data-new=issue][data-parent]")
		u.wait("диалог", `document.querySelector("#dlg-issue").open`)
		if !u.jsBool(`!document.querySelector("#dlg-issue .f-type").hidden && document.querySelector("#dlg-issue .f-project").hidden && document.querySelector("#dlg-issue option[value=epic]").disabled`) {
			t.Fatal("в эпике тип выбирается (без epic/subtask), проект скрыт")
		}
		u.fill("#dlg-issue input[name=title]", "В эпик")
		u.key("Enter")
		u.waitToast("Subtask created", false)
		var r struct {
			Tasks []store.Task `json:"items"`
		}
		u.api("GET", "/api/tasks?parent="+id(epic.ID), nil, &r)
		if len(r.Tasks) != 1 || r.Tasks[0].Title != "В эпик" {
			t.Fatalf("дочерние эпика: %+v", r.Tasks)
		}
	})
}

// DOSKA-172 (12): «+ New release» в шапке /releases, диалог с выбором проекта; без проекта страница тоже даёт создать.
func TestBrowserReleaseDialogDOSKA172(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.project("beta", "Бета")
		u.login()
		u.open("/releases?project=alpha")
		u.click("[data-new=release]")
		u.wait("диалог", `document.querySelector("#dlg-release").open`)
		u.wait("фокус на имени", `document.activeElement === document.querySelector("#dlg-release input[name=name]")`)
		u.key("Escape")
		u.wait("закрыт", `!document.querySelector("#dlg-release").open`)
		u.click("[data-new=release]")
		u.fill("#dlg-release input[name=name]", "1.0")
		u.setValue("#dlg-release select[name=project]", "beta")
		u.click("#dlg-release button.primary")
		u.waitToast("Release created", false)
		var r struct {
			Versions []store.Version `json:"items"`
		}
		u.api("GET", "/api/projects/beta/versions", nil, &r)
		if len(r.Versions) != 1 || r.Versions[0].Name != "1.0" {
			t.Fatalf("релизы беты: %+v", r.Versions)
		}
	})
}

// DOSKA-172 (13): «Save filter…» с бэклога, диалог, без перехода.
func TestBrowserSaveFilterFromBacklogDOSKA172(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.login()
		u.open("/backlog?project=alpha")
		u.click("[data-new=filter]")
		u.wait("диалог", `document.querySelector("#dlg-filter").open`)
		u.key("Escape")
		u.wait("закрыт", `!document.querySelector("#dlg-filter").open`)
		u.click("[data-new=filter]")
		u.fill("#dlg-filter input[name=name]", "Альфа-бэклог")
		u.key("Enter")
		u.waitToast("Filter saved", false)
		if !strings.Contains(u.url(), "/backlog") {
			t.Fatalf("ушли со страницы: %s", u.url())
		}
		var r struct {
			Filters []struct{ Name, JQL string } `json:"items"`
		}
		u.api("GET", "/api/filters", nil, &r)
		if len(r.Filters) != 1 || r.Filters[0].JQL != `project = "alpha"` {
			t.Fatalf("фильтры: %+v", r.Filters)
		}
	})
}

// DOSKA-172 (14): «Add link» — фокус в поле, поиск задачи по тексту, выбор из списка.
func TestBrowserLinkComboDOSKA172(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		a := u.task("alpha", "Исходная", nil)
		b := u.task("alpha", "Редкоеслово цель", nil)
		u.login()
		u.open("/browse/" + a.Handle())
		u.click("details.yt-add > summary")
		u.wait("фокус в поле", `document.activeElement === document.querySelector("form[data-form=link] input[name=to]")`)
		u.fill("form[data-form=link] input[name=to]", "Редкоеслово")
		u.wait("подсказка", `!!document.querySelector("ul.link-combo li[data-value]")`)
		if !u.jsBool(`document.querySelector("form[data-form=link] input[name=to]").getAttribute("aria-expanded") === "true"`) {
			t.Fatal("нет aria-expanded у комбобокса")
		}
		u.key("Enter") // выбор с клавиатуры
		if v := u.jsStr(`document.querySelector("form[data-form=link] input[name=to]").value`); v != b.Handle() {
			t.Fatalf("ключ в поле %q, ждали %q", v, b.Handle())
		}
		u.click("form[data-form=link] button")
		u.waitToast("Link added", false)
	})
}

// DOSKA-172 (3, 9, 10, 11): проект, метка, процесс и статус создаются диалогами с видимыми подписями,
// имя обязательно и идёт первым, ключ выводится из имени; Esc ничего не создаёт.
func TestBrowserSettingsDialogsDOSKA172(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.login()
		u.open("/settings/projects/alpha")

		// Проект.
		u.click("[data-new=project]")
		u.wait("диалог проекта", `document.querySelector("#dlg-project").open`)
		u.wait("фокус на имени", `document.activeElement === document.querySelector("#dlg-project input[name=name]")`)
		u.key("Escape")
		u.wait("закрыт", `!document.querySelector("#dlg-project").open`)
		u.click("[data-new=project]")
		u.fill("#dlg-project input[name=name]", "Infra Team")
		if v := u.jsStr(`document.querySelector("#dlg-project input[name=key]").value`); v != "infra-team" {
			t.Fatalf("ключ из имени: %q", v)
		}
		u.key("Enter")
		u.waitToast("Project created", false)
		u.wait("открыта страница нового проекта", `location.pathname === "/settings/projects/infra-team"`)
		var pr struct {
			Projects []store.Project `json:"items"`
		}
		u.api("GET", "/api/projects", nil, &pr)
		found := false
		for _, p := range pr.Projects {
			found = found || (p.Key == "infra-team" && p.Name == "Infra Team")
		}
		if !found {
			t.Fatalf("проект не создан: %+v", pr.Projects)
		}

		// Метка: имя обязательно.
		u.open("/settings/workspace")
		u.click("[data-new=label]")
		u.wait("диалог метки", `document.querySelector("#dlg-label").open`)
		u.key("Enter")
		u.never("метка без имени", `document.getElementById("toast").classList.contains("show")`, 500*time.Millisecond)
		u.fill("#dlg-label input[name=name]", "Bug fix")
		u.key("Enter")
		u.waitToast("Label created", false)

		// Процесс.
		u.open("/settings/workspace")
		u.click("[data-new=workflow]")
		u.wait("диалог процесса", `document.querySelector("#dlg-workflow").open`)
		u.key("Escape")
		u.wait("закрыт", `!document.querySelector("#dlg-workflow").open`)
		u.click("[data-new=workflow]")
		u.fill("#dlg-workflow input[name=name]", "Мой процесс")
		u.nav(func() { u.key("Enter") })
		u.wait("открыт новый процесс", `location.search.includes("wf=")`)

		// Статус: мини-форма, строка с ключом из названия, пустых строк нет.
		u.wait("редактор", `document.querySelectorAll("[data-statuses] tr").length > 0`)
		n := u.jsInt(`document.querySelectorAll("[data-statuses] tr").length`)
		u.click("[data-new=status]")
		u.wait("диалог статуса", `document.querySelector("#dlg-status").open`)
		u.key("Escape")
		u.wait("закрыт", `!document.querySelector("#dlg-status").open`)
		if m := u.jsInt(`document.querySelectorAll("[data-statuses] tr").length`); m != n {
			t.Fatalf("Esc добавил строку: %d -> %d", n, m)
		}
		u.click("[data-new=status]")
		u.fill("#dlg-status input[name=label]", "Big Review")
		u.key("Enter")
		u.wait("строка добавлена", `document.querySelectorAll("[data-statuses] tr").length === `+id(int64(n+1)))
		if !u.jsBool(`[...document.querySelectorAll("[data-statuses] tr")].some((r) => (r.querySelector("[data-f=key]") || {}).value === "big_review" && r.querySelector("[data-f=label]").value === "Big Review")`) {
			t.Fatal("статус с ключом big_review не добавлен")
		}
	})
}

// Подтверждение DoR/DoD открывается поверх модального «New issue» и нажимается настоящим щелчком.
func TestBrowserAckOverIssueDialogDOSKA172(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.login()
		u.open("/?project=alpha")
		u.click("#main [data-new=issue]:not([data-parent])")
		u.wait("диалог", `document.querySelector("#dlg-issue").open`)
		u.js(`window.__ack = "";
TB.ack((x) => x.ack_warnings ? Promise.resolve("ok") : Promise.reject(Object.assign(new Error("w"), {status: 409, data: {unmet: [{label: "DoR", items: ["AC written"]}]}})))
  .then((v) => { window.__ack = v; }, () => { window.__ack = "cancelled"; }); 0`, nil)
		u.ackDialog()
		u.click("#ack-dialog [data-ack-yes]")
		u.wait("подтверждено", `window.__ack === "ok"`)
		u.wait("диалог создания остался", `document.querySelector("#dlg-issue").open`)
	})
}

// «Save filter…» с доски: сохраняется весь фильтр панели (проект, тип, JQL), без ухода со страницы.
func TestBrowserSaveFilterFromBoardDOSKA172(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.login()
		u.open("/?project=alpha&type=bug&jql=priority+%3D+P1")
		u.click("[data-new=filter]")
		u.wait("диалог", `document.querySelector("#dlg-filter").open`)
		u.fill("#dlg-filter input[name=name]", "Баги P1")
		u.key("Enter")
		u.waitToast("Filter saved", false)
		var r struct {
			Filters []struct{ Name, JQL string } `json:"items"`
		}
		u.api("GET", "/api/filters", nil, &r)
		want := `project = "alpha" AND type in ("bug") AND (priority = P1)`
		if len(r.Filters) != 1 || r.Filters[0].JQL != want {
			t.Fatalf("фильтры: %+v, ждали %q", r.Filters, want)
		}
		if !strings.Contains(u.url(), "type=bug") {
			t.Fatalf("ушли со страницы: %s", u.url())
		}
	})
}

// Автообновление под открытым диалогом не теряет набранное и не закрывает его.
func TestBrowserDialogSurvivesRefreshDOSKA172(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.login()
		u.open("/sprints?project=alpha")
		u.click("[data-new=sprint]")
		u.wait("диалог", `document.querySelector("#dlg-sprint").open`)
		u.fill("#dlg-sprint input[name=name]", "Набрано")
		u.task("alpha", "Появилась", nil)
		u.refreshMark()
		u.waitFor("страница обновилась под диалогом", `!document.querySelector("#main [data-qa-stale]") || document.getElementById("stale") && !document.getElementById("stale").hidden`, refreshWait())
		if !u.jsBool(`document.querySelector("#dlg-sprint").open && document.querySelector("#dlg-sprint input[name=name]").value === "Набрано"`) {
			t.Fatal("диалог потерял ввод или закрылся")
		}
	})
}

// Обязательное имя из одних пробелов не создаёт сущность: ошибка остаётся в диалоге.
func TestBrowserDialogRejectsBlankNameDOSKA172(t *testing.T) {
	uiTest(t, func(u *U) {
		u.login()
		u.open("/sprints")
		u.click("[data-new=sprint]")
		u.wait("диалог", `document.querySelector("#dlg-sprint").open`)
		u.fill("#dlg-sprint input[name=name]", "   ")
		u.key("Enter")
		u.wait("ошибка в диалоге", `!document.querySelector("#dlg-sprint [data-dialog-err]").hidden`)
		if n := len(sprintNames(u)); n != 0 {
			t.Fatalf("создан спринт из пробелов: %d", n)
		}
	})
}

// Снимки диалогов 1440, светлая и тёмная тема (DOSKA172_SHOTS=каталог).
func TestBrowserDialogShotsDOSKA172(t *testing.T) {
	dir := os.Getenv("DOSKA172_SHOTS")
	if dir == "" {
		t.Skip("DOSKA172_SHOTS не задан")
	}
	os.MkdirAll(dir, 0o755)
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.task("alpha", "Одна", nil)
		u.login()
		u.viewport(1440, 900)
		shoot := func(name, path, open, dlg string, before func()) {
			u.open(path)
			if before != nil {
				before()
			}
			u.click(open)
			u.wait(name, `document.querySelector("`+dlg+`").open`)
			for _, dark := range []bool{false, true} {
				u.dark(dark)
				theme := "light"
				if dark {
					theme = "dark"
				}
				u.shot(filepath.Join(dir, name+"-"+theme+".png"), 1440)
			}
			u.dark(false)
			u.key("Escape")
		}
		shoot("new-sprint", "/sprints?project=alpha", "[data-new=sprint]", "#dlg-sprint", nil)
		shoot("new-issue", "/?project=alpha", "#main [data-new=issue]:not([data-parent])", "#dlg-issue", nil)
		shoot("new-release", "/releases?project=alpha", "[data-new=release]", "#dlg-release", nil)
		shoot("save-filter", "/backlog?project=alpha", "[data-new=filter]", "#dlg-filter", nil)
		shoot("new-project", "/settings/projects/alpha", "[data-new=project]", "#dlg-project", nil)
		shoot("new-label", "/settings/workspace", "[data-new=label]", "#dlg-label", nil)
		shoot("new-workflow", "/settings/workspace", "[data-new=workflow]", "#dlg-workflow", nil)
		u.manualDialogs()
		shoot("ask-delete-project", "/settings/projects/alpha", `button[data-act="delete-project"]`, "[data-ask]", nil)
	})
}
