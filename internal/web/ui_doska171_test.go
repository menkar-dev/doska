//go:build ui

package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

var settingsWF2 = []workflow.WStatus{
	{Key: "todo", Label: "Queue", Category: "backlog", Color: "#868e96"},
	{Key: "going", Label: "Going", Category: "active", Color: "#e8590c"},
	{Key: "done", Label: "Finished", Category: "done", Color: "#2b8a3e"},
}

func settingsProject(u *U, key string) service.ProjectDTO {
	var r struct {
		Projects []service.ProjectDTO `json:"items"`
	}
	u.api("GET", "/api/projects", nil, &r)
	for _, p := range r.Projects {
		if p.Key == key {
			return p
		}
	}
	u.Fatalf("проекта %s нет", key)
	return service.ProjectDTO{}
}

// settingsState — подпись состояния секции.
func settingsState(u *U, sec string) string {
	return u.jsStr(`document.querySelector("` + sec + ` [data-state]").textContent.trim()`)
}

// DOSKA-171: /settings ведёт на страницу проекта, проект выбирается один раз в шапке.
func TestBrowserSettingsProjectPickerDOSKA171(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("aaa", "Aaa")
		u.project("bbb", "Bbb")
		u.login()
		u.open("/settings")
		u.wait("страница проекта", `location.pathname.startsWith("/settings/projects/")`)
		if n := u.count("select[data-project-pick]"); n != 1 {
			t.Fatalf("выборов проекта %d", n)
		}
		if n := u.count("[data-cl-project], [data-cl-editors] select[data-cl-project]"); n != 0 {
			t.Fatalf("секции просят проект второй раз: %d", n)
		}
		u.nav(func() { u.setValue("select[data-project-pick]", "bbb") })
		u.wait("страница bbb", `location.pathname === "/settings/projects/bbb"`)
		u.open("/settings")
		u.wait("помнит последний", `location.pathname === "/settings/projects/bbb"`)
		for _, id := range []string{"general", "workflow", "board", "checklists", "links"} {
			if u.count("#"+id) != 1 {
				t.Errorf("секции %s нет", id)
			}
		}
	})
}

// Архивный проект: страница работает (нет кнопок сохранения), Unarchive и выбор проекта живы.
func TestBrowserSettingsArchivedDOSKA171(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("arc", "Arc")
		u.project("live", "Live")
		u.api("POST", "/api/projects/arc/archive", map[string]any{"confirm": true}, nil)
		u.login()
		u.open("/settings/projects/arc")
		u.wait("списки", `document.querySelectorAll("#checklists [data-cl]").length === 2`)
		if u.count("[data-save]") != 0 {
			t.Fatal("у архивного проекта есть кнопки сохранения")
		}
		u.click("[data-act=unarchive]")
		u.waitToast("Project restored", false)
		// complete: до конца загрузки обработчик select ещё не повешен, и change уходит в пустоту.
		u.wait("перечитано", `document.readyState === "complete" && !document.querySelector("[data-act=unarchive]") && !!document.querySelector("[data-act=archive]")`)
		u.nav(func() { u.setValue("select[data-project-pick]", "live") })
		u.wait("выбор проекта работает", `location.pathname === "/settings/projects/live"`)
	})
}

// Ошибка сохранения секции — «Save failed»; несохранённое при уходе со страницы спрашивает; ?cl= ведёт на проект.
func TestBrowserSettingsFailAndGuardDOSKA171(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("flr", "Flr")
		u.login()
		u.open("/settings?cl=flr")
		u.wait("страница проекта", `location.pathname === "/settings/projects/flr"`)
		u.fill("#g-name", "")
		u.click("#general [data-save]")
		u.wait("ошибка", `document.querySelector("#general [data-state]").textContent.trim() === "Save failed"`)
		if u.jsBool(`document.querySelector("#general [data-save]").disabled`) {
			t.Fatal("после ошибки нельзя повторить")
		}
		n := len(u.p.dialogs)
		u.open("/settings/projects/flr")
		if len(u.p.dialogs) <= n || !strings.Contains(strings.Join(u.p.dialogs[n:], "|"), "beforeunload") {
			t.Fatalf("уход из секции «Save failed» без предупреждения: %v", u.p.dialogs)
		}
		u.fill("#g-name", "")
		u.click("#general [data-save]")
		u.wait("ошибка снова", `document.querySelector("#general [data-state]").textContent.trim() === "Save failed"`)
		u.fill("#g-name", "Flr ok")
		u.click("#general [data-save]")
		u.wait("сохранено", `/^Saved \d/.test(document.querySelector("#general [data-state]").textContent.trim())`)
		u.fill("#g-name", "Flr again")
		u.wait("несохранённое", `document.querySelector("#general [data-state]").classList.contains("dirty")`)
		u.open("/settings/workspace")
		if !strings.Contains(strings.Join(u.p.dialogs, "|"), "beforeunload") {
			t.Fatalf("уход с несохранённой секции без предупреждения: %v", u.p.dialogs)
		}
	})
}

// General: состояние No changes → Unsaved → Saved, без перезагрузки; Ctrl+S сохраняет секцию.
func TestBrowserSettingsGeneralDOSKA171(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("gen", "Gen")
		u.login()
		u.open("/settings/projects/gen")
		u.js(`window.__keep = 1`, nil)
		if s := settingsState(u, "#general"); s != "No changes" || !u.jsBool(`document.querySelector("#general [data-save]").disabled`) {
			t.Fatalf("исходное состояние %q", s)
		}
		u.fill("#g-name", "Gen two")
		u.wait("несохранённое", `document.querySelector("#general [data-state]").classList.contains("dirty")`)
		if s := settingsState(u, "#general"); s != "Unsaved changes" {
			t.Fatalf("после правки %q", s)
		}
		u.click("#general [data-save]")
		u.waitToast("Project saved", false)
		u.wait("Saved", `/^Saved \d/.test(document.querySelector("#general [data-state]").textContent.trim())`)
		if !u.jsBool(`window.__keep === 1`) {
			t.Fatal("страница перезагрузилась при сохранении")
		}
		p := settingsProject(u, "gen")
		if p.Name != "Gen two" {
			t.Fatalf("имя %q", p.Name)
		}
		// Клавиатура: поле → Ctrl+S.
		u.fill("#g-name", "Gen three")
		u.key("Ctrl+S")
		u.wait("сохранено с клавиатуры", `/^Saved \d/.test(document.querySelector("#general [data-state]").textContent.trim()) && document.querySelector("#g-name").value === "Gen three"`)
		if p = settingsProject(u, "gen"); p.Name != "Gen three" {
			t.Fatalf("Ctrl+S: имя %q", p.Name)
		}
		// Деструктивное — отдельно и красным (button.danger вне подвала с Save).
		if !u.jsBool(`!!document.querySelector("#general .ps-zone button.danger[data-act=delete-project]") && !document.querySelector("#general > footer button.danger")`) {
			t.Fatal("удаление не вынесено в отдельный блок")
		}
	})
}

// Workflow: текущий процесс и превью цепочкой, смена с сопоставлением статусов.
func TestBrowserSettingsWorkflowDOSKA171(t *testing.T) {
	uiTest(t, func(u *U) {
		a := u.workflow("Flow A", laneStatuses, nil)
		b := u.workflow("Flow B", settingsWF2, nil)
		u.projectWithWorkflow("wfp", "Wfp", a)
		u.task("wfp", "On doing", map[string]any{"status": "doing"})
		u.login()
		u.open("/settings/projects/wfp")
		chain := u.jsStr(`[...document.querySelectorAll("#workflow .ps-flow .ps-st")].map((e) => e.textContent).join("|")`)
		if chain != "Backlog|To Do|In Progress|Code Review|Done|Won't Do" {
			t.Fatalf("цепочка статусов %q", chain)
		}
		if !u.jsBool(`document.querySelector("#workflow .ps-flow .ps-st.q").textContent === "To Do"`) {
			t.Fatal("статус очереди не помечен")
		}
		u.js(`document.querySelector("[data-wf-change]").open = true`, nil)
		u.setValue("[data-wf-new]", id(b))
		u.wait("план переезда", `document.querySelectorAll("[data-wf-change] [data-plan] select[data-from]").length > 0`)
		u.click("[data-wf-change] [data-plan] button.primary")
		u.waitToast("Project workflow changed", false)
		u.wait("цепочка нового процесса", `[...document.querySelectorAll("#workflow .ps-flow .ps-st")].map((e) => e.textContent).join("|") === "Queue|Going|Finished"`)
	})
}

// Board: показ бэклога сохраняется кнопкой секции, лимиты WIP — только чтение с именами из процесса.
func TestBrowserSettingsBoardDOSKA171(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Flow W", laneStatuses, nil)
		u.projectWithWorkflow("brd", "Brd", wf)
		u.login()
		u.open("/settings/projects/brd")
		rows := u.jsStr(`[...document.querySelectorAll("#board .ps-wip tbody tr")].map((r) => r.cells[0].textContent.trim() + "=" + r.cells[1].textContent.trim()).join("|")`)
		if !strings.Contains(rows, "In Progress=1") || !strings.Contains(rows, "Done=no limit") {
			t.Fatalf("лимиты: %q", rows)
		}
		if u.count("#board .ps-wip input, #board .ps-wip select") != 0 {
			t.Fatal("лимиты WIP правятся в проекте")
		}
		if !u.jsBool(`document.querySelector("#board a[href^='/settings/workspace?wf=']") !== null`) {
			t.Fatal("нет ссылки в процесс")
		}
		u.clickJS(`#board input[data-board-backlog]`)
		u.click("#board [data-board-save]")
		u.waitToast("Board setting saved", false)
		var v struct {
			ShowBacklog bool `json:"show_backlog"`
		}
		u.api("GET", "/api/projects/brd/board", nil, &v)
		if v.ShowBacklog {
			t.Fatal("настройка не сохранилась")
		}
	})
}

// DoR/DoD: переключатель и режим на одной строке, режим недоступен у выключенного списка.
func TestBrowserSettingsChecklistsDOSKA171(t *testing.T) {
	uiTest(t, func(u *U) {
		clProject(u, "chk", nil, nil)
		u.login()
		u.open("/settings/projects/chk")
		u.wait("списки", `document.querySelectorAll("#checklists [data-cl]").length === 2`)
		dod := `#checklists [data-cl=cf_dod] `
		if !u.jsBool(`document.querySelector("` + dod + `[data-cl-mode]").disabled`) {
			t.Fatal("режим доступен у выключенного списка")
		}
		u.clickJS(dod + `[data-cl-on]`)
		u.setValue(dod+`[data-cl-mode]`, "warn")
		if s := settingsState(u, "#checklists"); s != "Unsaved changes" {
			t.Fatalf("состояние %q", s)
		}
		u.click("#checklists [data-cl-save]")
		u.waitToast("Checklists saved", false)
		u.wait("Saved", `/^Saved \d/.test(document.querySelector("#checklists [data-state]").textContent.trim())`)
		if got := u.clGet("chk")["cf_dod"]; !got.Enabled || got.Mode != "warn" {
			t.Fatalf("сохранено %+v", got)
		}
	})
}

// Workspace: метка сохраняется строкой без перезагрузки, процесс — секцией; создание — по месту.
func TestBrowserSettingsWorkspaceDOSKA171(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("wsp", "Wsp")
		u.api("POST", "/api/labels", map[string]any{"key": "bug", "name": "Bug"}, nil)
		u.login()
		u.open("/settings/workspace")
		u.js(`window.__keep = 1`, nil)
		for _, id := range []string{"workflows", "labels", "log"} {
			if u.count("section#"+id) != 1 {
				t.Errorf("секции %s нет", id)
			}
		}
		if u.count("[data-project-pick]") != 0 {
			t.Fatal("в Workspace есть выбор проекта")
		}
		// Метка.
		u.fill(`tr[data-label=bug] input[name=name]`, "Bug fix")
		u.wait("несохранённое", `document.querySelector("#labels [data-state]").classList.contains("dirty")`)
		u.click(`tr[data-label=bug] button[data-act=save-label]`)
		u.waitToast("Label saved", false)
		u.wait("Saved", `/^Saved \d/.test(document.querySelector("#labels [data-state]").textContent.trim())`)
		if !u.jsBool(`window.__keep === 1`) {
			t.Fatal("страница перезагрузилась при сохранении метки")
		}
		// Ctrl+S сохраняет строку метки с фокусом.
		u.fill(`tr[data-label=bug] input[name=name]`, "Bug fix 2")
		u.key("Ctrl+S")
		u.wait("метка сохранена с клавиатуры", `/^Saved \d/.test(document.querySelector("#labels [data-state]").textContent.trim())`)
		var ls struct {
			Labels []store.Label `json:"items"`
		}
		u.api("GET", "/api/labels", nil, &ls)
		if len(ls.Labels) == 0 || ls.Labels[0].Name != "Bug fix 2" {
			t.Fatalf("Ctrl+S не сохранил метку: %+v", ls.Labels)
		}
		// Процесс: правка статуса → Unsaved → Save → Saved, без перезагрузки.
		u.wait("редактор", `document.querySelectorAll("[data-statuses] tr").length > 0`)
		if s := settingsState(u, "#workflows"); s != "No changes" {
			t.Fatalf("процесс до правок %q", s)
		}
		u.fill(`[data-statuses] tr:nth-child(2) input[data-f=label]`, "Renamed state")
		u.wait("процесс изменён", `document.querySelector("#workflows [data-state]").classList.contains("dirty")`)
		u.click("#workflows [data-save]")
		u.waitToast("Workflow saved", false)
		u.wait("Saved", `/^Saved \d/.test(document.querySelector("#workflows [data-state]").textContent.trim())`)
		if !u.jsBool(`window.__keep === 1`) {
			t.Fatal("страница перезагрузилась при сохранении процесса")
		}
		if !u.jsBool(`[...document.querySelectorAll("[data-statuses] input[data-f=label]")].some((i) => i.value === "Renamed state")`) {
			t.Fatal("правка потерялась после сохранения")
		}
	})
}

// Мобильный вид: страница не едет вбок, боковая навигация — лентой.
func TestBrowserSettingsMobileDOSKA171(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("mob", "Mob")
		u.login()
		u.viewport(390, 800)
		for _, path := range []string{"/settings/projects/mob", "/settings/workspace"} {
			u.open(path)
			u.wait("секции", `document.querySelector(".ps-sec") !== null`)
			if !u.jsBool(`document.documentElement.scrollWidth <= document.documentElement.clientWidth`) {
				t.Errorf("%s: страница шире экрана: %d > %d", path, u.jsInt(`document.documentElement.scrollWidth`), u.jsInt(`window.innerWidth`))
			}
			if !u.jsBool(`getComputedStyle(document.querySelector(".ps-side")).flexDirection === "row"`) {
				t.Errorf("%s: навигация не лентой", path)
			}
		}
	})
}

// Снимки 1440 светлая/тёмная и мобильный; только с DOSKA171_SHOTS=каталог.
func TestBrowserSettingsShotsDOSKA171(t *testing.T) {
	dir := os.Getenv("DOSKA171_SHOTS")
	if dir == "" {
		t.Skip("DOSKA171_SHOTS не задан")
	}
	os.MkdirAll(dir, 0o755)
	uiTest(t, func(u *U) {
		wf := u.workflow("Doska", laneStatuses, nil)
		u.projectWithWorkflow("doska", "Doska", wf)
		u.project("prilavok", "Prilavok")
		u.api("POST", "/api/labels", map[string]any{"key": "design", "name": "Design", "color": "#e64980"}, nil)
		u.api("POST", "/api/labels", map[string]any{"key": "ui", "name": "UI", "color": "#3b5bdb"}, nil)
		u.task("doska", "One", map[string]any{"status": "doing"})
		clSet(u, "doska", clOn("warn", "A"), nil)
		u.login()
		for _, dark := range []bool{false, true} {
			theme := "light"
			if dark {
				theme = "dark"
			}
			u.viewport(1440, 900)
			u.dark(dark)
			u.open("/settings/projects/doska")
			u.wait("списки", `document.querySelectorAll("#checklists [data-cl]").length === 2`)
			u.js(`document.querySelector("[data-wf-change]").open = true`, nil)
			u.fill("#g-name", "Doska board")
			u.shot(filepath.Join(dir, "project-1440-"+theme+".png"), 1440)
			u.open("/settings/workspace")
			u.wait("редактор", `document.querySelectorAll("[data-statuses] tr").length > 0`)
			u.shot(filepath.Join(dir, "workspace-1440-"+theme+".png"), 1440)
		}
		u.dark(false)
		u.viewport(390, 900)
		u.open("/settings/projects/doska")
		u.wait("списки", `document.querySelectorAll("#checklists [data-cl]").length === 2`)
		u.shot(filepath.Join(dir, "project-mobile-light.png"), 390)
	})
}
