//go:build ui

package web

// Тест на баг называется по ключу карточки: scripts/ui-test.sh -run BOARD35.

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// new → doing → review → shipped, review → doing, new/doing → dropped
var strictStatuses = []workflow.WStatus{
	{Key: "new", Label: "Новая", Category: "backlog", Color: "#868e96"},
	{Key: "doing", Label: "Делаем", Category: "active", Color: "#3b5bdb"},
	{Key: "review", Label: "Ревью", Category: "waiting", Color: "#b54708"},
	{Key: "shipped", Label: "Выкачено", Category: "done", Color: "#2b8a3e"},
	{Key: "dropped", Label: "Брошено", Category: "cancelled", Color: "#adb5bd"},
}

var strictTransitions = []workflow.Transition{
	{From: "new", To: "doing"}, {From: "doing", To: "review"}, {From: "review", To: "doing"}, {From: "review", To: "shipped"},
	{From: "new", To: "dropped"}, {From: "doing", To: "dropped"},
}

// на 1440 не влезают
var wideStatuses = []workflow.WStatus{
	{Key: "todo", Label: "Бэклог", Category: "backlog", Color: "#868e96"},
	{Key: "ready", Label: "Готова", Category: "active", Color: "#1971c2"},
	{Key: "doing", Label: "В работе", Category: "active", Color: "#3b5bdb"},
	{Key: "review", Label: "Код-ревью", Category: "waiting", Color: "#b54708"},
	{Key: "test", Label: "Тест", Category: "waiting", Color: "#7048e8"},
	{Key: "stage", Label: "Ждёт выката", Category: "waiting", Color: "#c2255c"},
	{Key: "deploy", Label: "Выкат", Category: "active", Color: "#0c8599"},
	{Key: "verify", Label: "Проверка", Category: "waiting", Color: "#e67700"},
	{Key: "done", Label: "Готово", Category: "done", Color: "#2b8a3e"},
	{Key: "cancelled", Label: "Отменена", Category: "cancelled", Color: "#adb5bd"},
}

func id(v int64) string { return strconv.FormatInt(v, 10) }

func rgb(hex string) string {
	v, _ := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	return fmt.Sprintf("rgb(%d, %d, %d)", v>>16, v>>8&0xff, v&0xff)
}

func (u *U) comments(taskID int64) []string {
	d, err := u.st.Detail(context.Background(), taskID)
	if err != nil {
		u.Fatalf("журнал #%d: %v", taskID, err)
	}
	var out []string
	for _, e := range d.Log {
		if e.Kind == "comment" && e.DeletedAt == "" {
			out = append(out, e.Text)
		}
	}
	return out
}

func TestBrowserCreateTask(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.login()
		u.open("/?project=alpha")
		u.clickUntil("#main [data-new=issue]:not([data-parent])", "диалог открыт", `document.querySelector("#dlg-issue").open`)
		f := `#dlg-issue `
		u.fill(f+"input[name=title]", "Новая из интерфейса")
		u.fill(f+"textarea[name=description]", "Описание из диалога")
		u.fill(f+"input[name=assignee]", "claude-dev")
		u.setValue(f+"input[name=due]", "2026-12-31")
		u.setValue(f+"select[name=type]", "bug")
		u.setValue(f+"select[name=project]", "alpha")
		u.setValue(f+"select[name=priority]", "P1")
		u.setValue(f+"select[name=estimate]", "3")
		u.click(f + "button.primary")
		u.waitToast("Created", false)
		u.wait("диалог закрыт", `!document.querySelector("#dlg-issue").open`)

		var list struct {
			Tasks []service.TaskDTO `json:"items"`
		}
		u.api("GET", "/api/tasks?backlog=1&project=alpha", nil, &list)
		if len(list.Tasks) != 1 {
			u.Fatalf("в бэклоге alpha %d задач, ждали 1", len(list.Tasks))
		}
		tk := list.Tasks[0]
		if tk.Title != "Новая из интерфейса" || tk.Type != "bug" || tk.Priority != 1 || tk.Description != "Описание из диалога" || tk.Assignee != "claude-dev" || tk.Due != "2026-12-31" || tk.Points == nil || *tk.Points != 3 || tk.Category != "backlog" {
			u.Errorf("создана не такая: %+v", tk)
		}
		u.wait("счётчик бэклога на доске", `document.querySelector("[data-backlog-panel] .colh .n").textContent.includes("1 issue")`)
		u.open("/backlog?project=alpha")
		u.wait("задача в бэклоге", `!!document.querySelector('li.row[data-id="`+id(tk.ID)+`"]')`)
	})
}

func TestBrowserEditTaskAllFieldsBOARD16(t *testing.T) { editTaskAllFields(t, false) }

func TestBrowserEditTaskAllFieldsFastRefreshDOSKA252(t *testing.T) { editTaskAllFields(t, true) }

func editTaskAllFields(t *testing.T, fastRefresh bool) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "Старое имя", map[string]any{"priority": "P2"})
		u.login()
		if fastRefresh {
			if refreshMS() == 0 {
				u.t.Skip("UI_REFRESH_MS=0: автообновление выключено, гонку DOSKA-252 не воспроизвести")
			}
			u.refreshEvery(100)
			if err := u.p.call(u.ctx, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": `(() => { const f = window.fetch.bind(window);
  window.fetch = async (url, o) => { const r = await f(url, o);
    if (o && o.cache === "no-store") await new Promise((ok) => setTimeout(ok, 700));
    return r; }; })();`}, nil); err != nil {
				u.t.Fatalf("задержка автообновления: %v", err)
			}
		} else {
			u.slowRefresh()
		}
		u.open("/browse/" + id(tk.ID))
		u.clickUntil("h1.yt-summary", "заголовок в правке", `document.querySelector("[data-inline-input=title]")`)
		u.js(`document.querySelector("[data-inline-input=title]").select()`, nil)
		u.typeText("Новое имя")
		u.key("Enter")
		u.waitToast("Summary saved", false)
		u.clickUntil(".yt-desc", "описание в правке", `document.querySelector("textarea[data-inline-input=description]")`)
		u.typeText("Описание **жирное**")
		u.ctrlEnter()
		u.waitToast("Description saved", false)
		u.clickUntil("[data-add-refs]", "ссылки в правке", `document.querySelector("textarea[data-inline-input=refs]")`)
		u.typeText("qa/ui-suite")
		u.ctrlEnter()
		u.waitToast("References saved", false)
		// страница короче после подмены: щелчок, нацеленный раньше, попадал в соседнее поле
		settled := func() {
			if !fastRefresh {
				u.wait("сохранённое на странице", `!document.querySelector(".fr.saving")`)
			}
		}
		pick := func(field, value, toast string) {
			row := ".fr[data-field=" + field + "]"
			u.clickUntil(row, "выбор "+field, `document.querySelector(`+jsq(row+` .yt-pop .opt[data-value="`+value+`"]`)+`)`)
			u.click(row + ` .yt-pop .opt[data-value="` + value + `"]`)
			u.waitToast(toast, false)
			settled()
		}
		input := func(field, value, toast string) {
			row := ".fr[data-field=" + field + "]"
			u.clickUntil(row, "поле "+field, `document.querySelector(`+jsq(row+" .yt-pop input")+`)`)
			u.setValue(row+" .yt-pop input", value)
			u.click(row + " .yt-pop button.primary")
			u.waitToast(toast, false)
			settled()
		}
		pick("type", "bug", "Type: ")
		pick("priority", "P0", "Priority: P0")
		u.click(".fr[data-field=assignee]")
		u.fill(".fr[data-field=assignee] .yt-pop .q", "claude-dev")
		u.wait("пункт нового имени", `document.querySelector(".fr[data-field=assignee] .yt-pop .opt.free")`)
		u.key("Enter")
		u.waitToast("Assignee: claude-dev", false)
		settled()
		u.click(".fr[data-field=tags]")
		u.fill(".fr[data-field=tags] .yt-pop .q", "ui-qa")
		u.wait("пункт новой метки", `document.querySelector(".fr[data-field=tags] .yt-pop .opt.free")`)
		u.key("Enter")
		u.click(".yt-created")
		u.waitToast("Labels: ", false)
		settled()
		input("start_date", "2026-12-01", "Start date: 2026-12-01")
		input("due", "2026-12-31", "Due date: 2026-12-31")
		pick("estimate", "5", "Estimation: ")
		input("estimate_hours", "4", "Original estimate: 4")
		input("remaining_hours", "3", "Remaining: ")
		pick("value", "4", "Value: ")
		u.wait("заголовок на странице", `document.querySelector("h1").textContent.includes("Новое имя")`)

		got := u.get(tk.ID)
		var raw map[string]any
		u.api("GET", "/api/tasks/"+id(tk.ID), nil, &raw)
		checks := []struct {
			name string
			ok   bool
		}{
			{"title", got.Title == "Новое имя"},
			{"type", got.Type == "bug"},
			{"description", got.Description == "Описание **жирное**"},
			{"priority", got.Priority == 0},
			{"assignee", got.Assignee == "claude-dev"},
			{"tags", len(got.Tags) == 1 && got.Tags[0] == "ui-qa"},
			{"start_date", got.Start == "2026-12-01"},
			{"due", got.Due == "2026-12-31"},
			{"estimate", got.Points != nil && *got.Points == 5},
			{"estimate_hours", got.Hours != nil && *got.Hours == 4},
			{"remaining_hours", fmt.Sprint(raw["remaining_hours"]) == "3"},
			{"value", got.Value != nil && *got.Value == 4},
			{"refs", got.Refs == "qa/ui-suite"},
		}
		for _, c := range checks {
			if !c.ok {
				u.Errorf("поле %s не сохранилось: %+v / remaining_hours=%v", c.name, got, raw["remaining_hours"])
			}
		}

		u.clickUntil("#main [data-new=issue][data-parent]", "диалог подзадачи", `document.querySelector("#dlg-issue").open`)
		u.wait("фокус на имени", `document.activeElement === document.querySelector("#dlg-issue input[name=title]")`)
		u.fill("#dlg-issue input[name=title]", "Подзадача из интерфейса")
		u.click("#dlg-issue button.primary")
		u.waitToast("Subtask created", false)
		var list struct {
			Tasks []service.TaskDTO `json:"items"`
		}
		u.api("GET", "/api/tasks?project=alpha", nil, &list)
		var sub *service.TaskDTO
		for i := range list.Tasks {
			if list.Tasks[i].Title == "Подзадача из интерфейса" {
				sub = &list.Tasks[i]
			}
		}
		if sub == nil {
			u.Fatalf("подзадача не создана: %+v", list.Tasks)
		}
		d, err := u.st.Detail(context.Background(), sub.ID)
		if err != nil || d.Relations.Parent == nil || d.Relations.Parent.ID != tk.ID {
			u.Errorf("у подзадачи нет родителя #%d: %v %+v", tk.ID, err, d.Relations)
		}
	})
}

func TestBrowserStatusSelect(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "Двигаем", map[string]any{"status": "in_progress"})
		u.login()
		u.open("/?project=alpha")
		u.wait("карточка в работе", u.inCol(tk.ID, "in_progress"))
		u.setValue(`select[data-status-of="`+id(tk.ID)+`"]`, "done")
		u.waitToast("State changed", false)
		u.wait("карточка в «Готово»", u.inCol(tk.ID, "done"))
		if st := u.get(tk.ID).Status; st != "done" {
			u.Errorf("статус на сервере %q", st)
		}
	})
}

const dragJS = `((src, dst) => {
  const c = document.querySelector(src), col = document.querySelector(dst);
  if (!c || !col) return {err: "нет " + (c ? dst : src)};
  if (c.getAttribute("draggable") !== "true") return {err: "карточка не перетаскивается"};
  const dt = new DataTransfer();
  const fire = (el, type) => { const r = el.getBoundingClientRect();
    const ev = new DragEvent(type, {bubbles: true, cancelable: true, dataTransfer: dt, clientX: r.left + r.width / 2, clientY: r.top + 30});
    el.dispatchEvent(ev); return ev.defaultPrevented; };
  fire(c, "dragstart");
  const lit = [...document.querySelectorAll(".col.can-drop")].map((x) => x.dataset.dropStatus || x.dataset.dropCat);
  const target = col.querySelector("h2") || col;
  fire(target, "dragenter");
  const accepted = fire(target, "dragover");
  if (accepted) fire(target, "drop");
  fire(c, "dragend");
  return {lit, accepted};
})(%s, %s)`

type dragResult struct {
	Lit      []string
	Accepted bool
	Err      string
}

func (u *U) drag(taskID int64, col string) dragResult {
	var r dragResult
	u.js(fmt.Sprintf(dragJS, jsq(cardSel(taskID)), jsq(`.board .col[data-drop-status="`+col+`"]`)), &r)
	if r.Err != "" {
		u.Fatalf("перетаскивание: %s", r.Err)
	}
	return r
}

func TestBrowserStatusDragDrop(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Строгий", strictStatuses, strictTransitions)
		u.projectWithWorkflow("strict", "Строгий проект", wf)
		tk := u.task("strict", "Тащим", map[string]any{"status": "doing"})
		u.login()
		u.open("/?project=strict")
		u.wait("карточка в «Делаем»", u.inCol(tk.ID, "doing"))

		opts := u.jsStr(`[...document.querySelectorAll('select[data-status-of="` + id(tk.ID) + `"] option')].map((o) => o.value).join(" ")`)
		if strings.Contains(opts, "shipped") || !strings.Contains(opts, "review") {
			u.Errorf("список статусов на карточке «Делаем»: %q — ждали review и без shipped", opts)
		}

		r := u.drag(tk.ID, "shipped")
		if r.Accepted || strings.Join(r.Lit, " ") != "review" {
			u.Errorf("doing → shipped: подсвечены %v, принято %v; ждали только review и отказ", r.Lit, r.Accepted)
		}
		u.never("запрос на запрещённый переход", `document.getElementById("toast").classList.contains("show")`, 700*time.Millisecond)
		if st := u.get(tk.ID).Status; st != "doing" {
			u.Fatalf("после броска в запрещённую колонку статус %q", st)
		}

		r = u.drag(tk.ID, "review")
		if !r.Accepted {
			u.Fatalf("doing → review не принят: %+v", r)
		}
		u.waitToast("State changed", false)
		u.wait("карточка в «Ревью»", u.inCol(tk.ID, "review"))

		u.click("header form.search input")
		u.patch(tk.ID, map[string]any{"status": "doing"})
		r = u.drag(tk.ID, "shipped")
		if !r.Accepted {
			u.Fatalf("устаревшая страница не пустила review → shipped: %+v", r)
		}
		u.waitToast("Ревью", true)
		u.wait("после отказа карточка в «Делаем»", u.inCol(tk.ID, "doing"))
		if st := u.get(tk.ID).Status; st != "doing" {
			u.Errorf("после отказа статус %q", st)
		}
	})
}

func TestBrowserCommentBOARD35(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "Обсуждаем", nil)
		u.login()
		u.open("/browse/" + id(tk.ID))
		ta := "form[data-form=comment] textarea"
		btn := "form[data-form=comment] button"

		u.click(btn) // required не даёт отправить
		u.never("тост после пустого комментария", `document.getElementById("toast").classList.contains("show")`, 500*time.Millisecond)
		u.fill(ta, "   ")
		u.click(btn)
		u.waitToast("comment is empty", true)
		if c := u.comments(tk.ID); len(c) != 0 {
			u.Fatalf("пустой комментарий принят: %q", c)
		}

		u.fill(ta, "Первый комментарий из интерфейса")
		u.click(btn)
		u.waitToast("Comment added", false)
		u.wait("комментарий в журнале", `[...document.querySelectorAll("ol.entries .entry-text")].some((e) => e.textContent.includes("Первый комментарий из интерфейса"))`)
		u.wait("перечитано после отправки", `!document.querySelector(`+jsq(btn)+`).hasAttribute("aria-busy")`)
		if v := u.jsStr(`document.querySelector(` + jsq(ta) + `).value`); v != "" {
			u.Errorf("после отправки текст остался или вернулся в поле: %q", v)
		}

		u.fill(ta, "Двойной щелчок")
		u.click(btn)
		u.click(btn)
		u.waitToast("Comment added", false)
		u.wait("поле очищено", `document.querySelector(`+jsq(ta)+`).value === ""`)
		n := 0
		for _, c := range u.comments(tk.ID) {
			if c == "Двойной щелчок" {
				n++
			}
		}
		if n != 1 {
			u.Errorf("двойной щелчок дал %d комментариев", n)
		}
	})
}

func TestBrowserSprintLifecycle(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "В спринт", map[string]any{"estimate": 3})
		u.login()
		u.open("/sprints?project=alpha")
		u.click("[data-new=sprint]")
		u.wait("диалог спринта", `document.querySelector("#dlg-sprint").open`)
		cf := "#dlg-sprint "
		u.fill(cf+"input[name=name]", "Альфа-1")
		u.fill(cf+"textarea[name=goal]", "Цель спринта")
		u.click(cf + "button.primary")
		u.waitToast("Sprint planned", false)
		u.wait("спринт на странице", `[...document.querySelectorAll("article.sprint h2")].some((h) => h.textContent.includes("Альфа-1"))`)
		var sps []store.Sprint
		var resp struct {
			Sprints []store.Sprint `json:"items"`
		}
		u.api("GET", "/api/sprints", nil, &resp)
		sps = resp.Sprints
		if len(sps) != 1 || sps[0].Name != "Альфа-1" || sps[0].Goal != "Цель спринта" {
			u.Fatalf("спринты: %+v", sps)
		}
		sp := sps[0].ID

		u.click(`.sprint-backlog [data-sprint-quick="` + id(tk.ID) + `"]`)
		u.waitToast("→ Альфа-1", false)
		u.wait("задача в спринте", `!!document.querySelector('article.sprint[data-sprint="`+id(sp)+`"] li.srow[data-id="`+id(tk.ID)+`"]')`)

		u.renameSprint(sp, "Альфа-2")
		u.wait("новое имя", `document.querySelector('article.sprint[data-sprint="`+id(sp)+`"] h2').textContent.includes("Альфа-2")`)

		u.click(`form[data-sprint-start="` + id(sp) + `"] button`)
		u.waitToast("Sprint started", false)
		u.wait("спринт идёт", `!!document.querySelector('article.sprint.active[data-sprint="`+id(sp)+`"]')`)

		u.renameSprint(sp, "Альфа-3")
		u.wait("имя идущего", `document.querySelector("article.sprint.active h2").textContent.includes("Альфа-3")`)

		u.open("/?project=alpha&sprint=active")
		u.wait("шапка доски спринта", `(document.querySelector(".sprint-head") || {textContent: ""}).textContent.includes("Альфа-3")`)

		u.open("/sprints?project=alpha")
		u.setValue(`form[data-sprint-complete="`+id(sp)+`"] select[name=move_to]`, "backlog")
		u.click(`form[data-sprint-complete="` + id(sp) + `"] button`)
		u.waitToast("Sprint completed", false)
		u.wait("спринт среди закрытых", `[...document.querySelectorAll("details.closed-sprints td")].some((td) => td.textContent.includes("Альфа-3"))`)
		if s := u.getSprint(sp); s.State != "closed" || s.Name != "Альфа-3" {
			u.Errorf("спринт на сервере: %+v", s)
		}
		if d := u.dialogs(); !strings.Contains(strings.Join(d, "|"), "Complete the sprint?") {
			u.Errorf("завершение без подтверждения: %q", d)
		}
	})
}

func TestBrowserSprintNameBOARD21(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		active := u.sprint("alpha", "Идущий", nil)
		u.startSprint(active.ID)
		withEnd := u.sprint("alpha", "С концом", map[string]any{"start_date": "2027-01-04", "end_date": "2027-01-18"})
		u.login()
		u.open("/sprints?project=alpha")

		n := u.count(`article.sprint[data-sprint="` + id(withEnd.ID) + `"] input[name=end_date]`)
		if n != 1 {
			u.Errorf("у запланированного спринта с концом полей «конец»: %d, ждали одно (в «Изменить»)", n)
		}

		u.click("[data-new=sprint]")
		u.wait("диалог спринта", `document.querySelector("#dlg-sprint").open`)
		u.fill("#dlg-sprint input[name=name]", "Мой спринт")
		u.click("#dlg-sprint button.primary")
		u.waitToast("Sprint planned", false)
		var resp struct {
			Sprints []store.Sprint `json:"items"`
		}
		u.api("GET", "/api/sprints", nil, &resp)
		found := false
		for _, s := range resp.Sprints {
			found = found || s.Name == "Мой спринт"
			if strings.HasPrefix(s.Name, "Спринт ") {
				u.Errorf("спринт получил имя по умолчанию: %q", s.Name)
			}
		}
		if !found {
			u.Errorf("нет спринта «Мой спринт»: %+v", resp.Sprints)
		}

		a := `article.sprint.active[data-sprint="` + id(active.ID) + `"] `
		u.click(a + "button[data-sprint-edit-open]")
		u.fill(a+"form[data-sprint-edit] input[name=name]", "Идущий, правка формой")
		u.click(a + "form[data-sprint-edit] button")
		u.waitToast("Sprint saved", false)
		u.wait("имя идущего из формы", `document.querySelector(`+jsq(a+"h2")+`).textContent.includes("Идущий, правка формой")`)
		if s := u.getSprint(active.ID); s.Name != "Идущий, правка формой" || s.State != "active" {
			u.Errorf("идущий спринт на сервере: %+v", s)
		}
	})
}

func TestBrowserSharedSprintBoardDOSKA31(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.project("beta", "Бета")
		sp := u.sprint("alpha", "Общий спринт", nil)
		a := u.task("alpha", "Задача Альфы", map[string]any{"sprint": sp.ID, "status": "in_progress"})
		b := u.task("beta", "Задача Беты", map[string]any{"sprint": sp.ID, "status": "in_progress"})
		out := u.task("beta", "Вне спринта", map[string]any{"status": "in_progress"})
		u.startSprint(sp.ID)
		u.login()

		u.open("/")
		u.wait("доска идущего спринта по умолчанию", `!!document.querySelector(".sprint-head") && !!document.querySelector('`+cardSel(a.ID)+`')`)
		if !strings.Contains(u.text(".sprint-head"), "Общий спринт") || u.count(cardSel(b.ID)) != 1 || u.count(cardSel(out.ID)) != 0 {
			u.Errorf("по умолчанию: шапка %q, карточка беты %d, вне спринта %d", u.text(".sprint-head"), u.count(cardSel(b.ID)), u.count(cardSel(out.ID)))
		}
		if v := u.jsStr(`document.querySelector("form.filters select[name=sprint]").value`); v != "active" {
			u.Errorf("фильтр спринта показывает %q, а доска открыта на идущем", v)
		}
		for _, start := range []string{"active", id(sp.ID)} {
			u.open("/?sprint=" + start)
			u.nav(func() { u.setValue("form.filters select[name=project]", "beta") })
			u.wait("доска беты на том же спринте", `!!document.querySelector('`+cardSel(b.ID)+`')`)
			if !strings.Contains(u.text(".sprint-head"), "Общий спринт") || u.count(cardSel(a.ID)) != 0 || u.count(cardSel(out.ID)) != 0 {
				u.Errorf("sprint=%s, бета: шапка %q, карточка альфы %d, вне спринта %d", start, u.text(".sprint-head"), u.count(cardSel(a.ID)), u.count(cardSel(out.ID)))
			}
			if n := u.count("p.hint a[href='/sprints']"); n != 0 {
				u.Errorf("sprint=%s: пояснения про снятый фильтр быть не должно", start)
			}
		}
		u.nav(func() { u.setValue("form.filters select[name=sprint]", "") })
		u.wait("вся доска беты", `!!document.querySelector('`+cardSel(out.ID)+`')`)
		if u.count(".sprint-head") != 0 {
			u.Errorf("«все спринты»: осталась шапка спринта")
		}
	})
}

func TestBrowserAllProjectsColumnsByStatusDOSKA31(t *testing.T) {
	uiTest(t, func(u *U) {
		legacyStandardWorkflow(t, u.st) // колонка общей доски берёт цвет у первого процесса с таким ключом
		colorize := func(f *store.WorkflowInput) {
			for i := range f.Statuses {
				switch f.Statuses[i].Key {
				case "ready":
					f.Statuses[i].Color = "#868e96"
				case "in_progress":
					f.Statuses[i].Color = "#3b5bdb"
				case "review":
					f.Statuses[i].Color = "#f08c00"
				}
			}
		}
		fa := store.DoskaFlow()
		colorize(&fa)
		fb := store.DoskaFlow()
		fb.Name = "Doska 2"
		colorize(&fb)
		qa := workflow.WStatus{Key: "qa", Label: "Testing", Color: "#7048e8", Category: "active"}
		fb.Statuses = append(fb.Statuses[:4], append([]workflow.WStatus{qa}, fb.Statuses[4:]...)...)
		fb.Transitions = append(fb.Transitions, workflow.Transition{From: "review", To: "qa"}, workflow.Transition{From: "qa", To: "done"})
		u.projectWithWorkflow("alpha", "Alpha", u.workflow(fa.Name, fa.Statuses, fa.Transitions))
		u.projectWithWorkflow("beta", "Beta", u.workflow(fb.Name, fb.Statuses, fb.Transitions))
		a := u.task("alpha", "Alpha card", map[string]any{"status": "ready"})
		b := u.task("beta", "Beta card", map[string]any{"status": "ready"})
		q := u.task("beta", "Beta testing", map[string]any{"status": "ready"})
		for _, id := range []int64{a.ID, b.ID, q.ID} {
			u.patch(id, map[string]any{"status": "in_progress"})
		}
		u.patch(q.ID, map[string]any{"status": "review"})
		u.patch(q.ID, map[string]any{"status": "qa"})
		u.login()

		u.open("/?sprint=")
		u.wait("общая доска", `!!document.querySelector('`+cardSel(a.ID)+`')`)
		var keys []string
		u.js(`[...document.querySelectorAll(".board .col")].map((c) => c.dataset.dropStatus || "категория:" + c.dataset.dropCat)`, &keys)
		seen := map[string]bool{}
		for _, k := range keys {
			if seen[k] || strings.HasPrefix(k, "категория:") {
				u.Errorf("колонки общей доски: %q повторяется или это категория: %v", k, keys)
			}
			seen[k] = true
		}
		for _, k := range []string{"ready", "in_progress", "review", "qa", "done"} {
			if !seen[k] {
				u.Errorf("нет колонки статуса %s: %v", k, keys)
			}
		}
		if seen["backlog"] || seen["cancelled"] {
			u.Errorf("в колонках общей доски бэклог или отменённые: %v", keys)
		}
		u.wait("карточки обоих проектов в одной колонке", u.inCol(a.ID, "in_progress")+" && "+u.inCol(b.ID, "in_progress")+" && "+u.inCol(q.ID, "qa"))
		var colors map[string]string
		u.js(`Object.fromEntries([...document.querySelectorAll(".board .colh")].map((c) => [c.dataset.col, getComputedStyle(c).borderTopColor]))`, &colors)
		for k, want := range map[string]string{"ready": "#868e96", "in_progress": "#3b5bdb", "review": "#f08c00", "qa": "#7048e8"} {
			if colors[k] != rgb(want) {
				u.Errorf("колонка %s: цвет %q, ждали %s", k, colors[k], rgb(want))
			}
		}
		idx := func(k string) int {
			for i, x := range keys {
				if x == k {
					return i
				}
			}
			return -1
		}
		if idx("qa") != idx("review")+1 {
			u.Errorf("порядок колонок: %v", keys)
		}
	})
}

// имя продолжения укладывается в 60
func TestBrowserSprintCompleteLongNameBOARD29(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		long := strings.Repeat("Длинное имя спринта ", 3)[:50]
		long = strings.TrimSpace(long)
		sp := u.sprint("alpha", long, nil)
		done := u.task("alpha", "Сделанная", map[string]any{"estimate": 3, "sprint": sp.ID})
		open := u.task("alpha", "Несделанная", map[string]any{"estimate": 5, "sprint": sp.ID})
		u.startSprint(sp.ID)
		u.patch(done.ID, map[string]any{"status": "done"})
		u.patch(open.ID, map[string]any{"status": "in_progress"})
		u.login()
		u.open("/sprints?project=alpha")
		cf := `form[data-sprint-complete="` + id(sp.ID) + `"] `
		u.setValue(cf+"select[name=move_to]", "new")
		u.click(cf + "button")
		u.wait("диалог продолжения", `document.querySelector("#dlg-sprint").open`)
		u.click("#dlg-sprint button.primary")
		u.waitToast("Sprint completed", false)
		u.wait("спринт-продолжение", `[...document.querySelectorAll("article.sprint h2")].some((h) => h.textContent.includes("continued"))`)
		var resp struct {
			Sprints []store.Sprint `json:"items"`
		}
		u.api("GET", "/api/sprints", nil, &resp)
		for _, s := range resp.Sprints {
			if s.State == "planned" && (len([]rune(s.Name)) > 60 || !strings.Contains(s.Name, "continued")) {
				u.Errorf("имя продолжения: %q (%d знаков)", s.Name, len([]rune(s.Name)))
			}
		}
		u.click("details.closed-sprints > summary")
		row := u.jsStr(`[...document.querySelectorAll("details.closed-sprints tbody tr")].map((r) => r.textContent.replace(/\s+/g, " ")).join("|")`)
		if !strings.Contains(row, "3 of 8") {
			u.Errorf("закрытый спринт: %q — ждали «3 of 8»", row)
		}
	})
}

func TestBrowserSprintRenameFromHeaderBOARD33(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		act := u.sprint("alpha", "Идущий", nil)
		u.startSprint(act.ID)
		p1 := u.sprint("alpha", "План-1", nil)
		p2 := u.sprint("alpha", "План-2", nil)
		u.login()
		u.open("/sprints?project=alpha")
		if n := u.count("button[data-sprint-edit-open]"); n != 3 {
			u.Errorf("✎ у %d спринтов, ждали у трёх", n)
		}

		u.click(`button[data-sprint-edit-open="` + id(p2.ID) + `"]`)
		u.renameSprint(p1.ID, "План-1б")
		u.wait("новое имя план-1", `document.querySelector('article[data-sprint="`+id(p1.ID)+`"] h2').textContent.includes("План-1б")`)
		if !u.jsBool(`document.querySelector('article[data-sprint="` + id(p2.ID) + `"] details.rel-edit').open`) {
			u.Errorf("раскрытая «Изменить» второго спринта закрылась после действия")
		}

		u.renameSprint(act.ID, "Идущий-2")
		u.wait("новое имя идущего", `document.querySelector("article.sprint.active h2").textContent.includes("Идущий-2")`)
		if s := u.getSprint(act.ID); s.Name != "Идущий-2" {
			u.Errorf("имя после сохранения %q", s.Name)
		}
	})
}

func TestBrowserRenamedSprintEverywhereDOSKA41(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.project("beta", "Бета")
		sa := u.sprint("alpha", "Старое имя", nil)
		ta := u.task("alpha", "Задача Альфы", map[string]any{"sprint": sa.ID, "status": "in_progress"})
		u.task("alpha", "Бэклог Альфы", map[string]any{"sprint": sa.ID})
		u.task("beta", "Задача Беты", map[string]any{"sprint": sa.ID, "status": "in_progress"})
		u.startSprint(sa.ID)
		u.login()

		u.open("/?project=alpha&sprint=active")
		u.wait("шапка со старым именем", `(document.querySelector(".sprint-head") || {textContent: ""}).textContent.includes("Старое имя")`)

		u.open("/sprints?project=alpha")
		u.renameSprint(sa.ID, "Новое имя")

		noOld := func(where string) {
			u.wait(where+": новое имя на странице", `document.body.textContent.includes("Новое имя")`)
			if txt := u.jsStr(`document.title + " " + document.body.innerHTML`); strings.Contains(txt, "Старое имя") {
				i := strings.Index(txt, "Старое имя")
				u.Errorf("%s: старое имя на странице: …%s…", where, txt[max(0, i-120):min(len(txt), i+60)])
			}
		}
		u.nav(func() { u.setValue("form.filters select[name=project]", "beta") })
		u.nav(func() { u.setValue("form.filters select[name=project]", "alpha") })
		noOld("спринты после смены проекта")

		u.open("/?project=beta&sprint=active")
		u.nav(func() { u.setValue("form.filters select[name=project]", "alpha") })
		noOld("доска спринта после смены проекта")
		if !strings.Contains(u.text(".sprint-head"), "Новое имя") {
			u.Errorf("шапка доски спринта: %q", u.text(".sprint-head"))
		}
		u.nav(func() { u.js("history.back()", nil) })
		u.nav(func() { u.js("history.forward()", nil) })
		noOld("доска спринта после «Назад» и «Вперёд»")

		u.open("/?project=beta")
		u.nav(func() { u.setValue("form.filters select[name=project]", "alpha") })
		noOld("доска альфы после смены проекта")
		if opts := u.jsStr(`[...document.querySelectorAll("form.filters select[name=sprint] option")].map((o) => o.textContent).join("|")`); !strings.Contains(opts, "Новое имя") {
			u.Errorf("в фильтре спринта нет нового имени: %q", opts)
		}
		u.open("/backlog?project=beta")
		u.nav(func() { u.setValue("form.filters select[name=project]", "alpha") })
		noOld("бэклог альфы после смены проекта")
		u.open("/")
		noOld("общая доска")
		u.open("/browse/" + id(ta.ID))
		noOld("страница задачи")

		for _, path := range []string{"/?project=alpha&sprint=" + id(sa.ID), "/backlog?project=alpha"} {
			u.open(path)
			u.wait(path+": имя до переименования", `document.body.textContent.includes("Новое имя")`)
			u.api("PATCH", "/api/sprints/"+id(sa.ID), map[string]any{"name": "Третье имя"}, nil)
			u.waitFor(path+": новое имя без перехода", `document.querySelector("#main").textContent.includes("Третье имя") && !document.querySelector("#main").textContent.includes("Новое имя")`, refreshWait())
			u.api("PATCH", "/api/sprints/"+id(sa.ID), map[string]any{"name": "Новое имя"}, nil)
		}
	})
}

func TestBrowserAutoRefreshPagesBOARD40(t *testing.T) {
	type pageCase struct {
		name, path string
		change     func(u *U, base *service.TaskDTO) string
	}
	cases := []pageCase{
		{"board", "/?project=alpha", func(u *U, _ *service.TaskDTO) string {
			tk := u.task("alpha", "Появилась на доске", map[string]any{"status": "in_progress"})
			return `!!document.querySelector('` + cardSel(tk.ID) + `')`
		}},
		{"backlog", "/backlog?project=alpha", func(u *U, _ *service.TaskDTO) string {
			tk := u.task("alpha", "Появилась в бэклоге", nil)
			return `!!document.querySelector('li.row[data-id="` + id(tk.ID) + `"]')`
		}},
		{"task", "/browse/{id}", func(u *U, base *service.TaskDTO) string {
			u.api("POST", "/api/tasks/"+id(base.ID)+"/comments", map[string]any{"text": "Комментарий агента"}, nil)
			return `document.querySelector("ol.entries").textContent.includes("Комментарий агента")`
		}},
		{"search", "/search?jql=" + url.QueryEscape("project = alpha"), func(u *U, _ *service.TaskDTO) string {
			tk := u.task("alpha", "Появилась в поиске", nil)
			return `!!document.querySelector('tr.yt-row[data-id="` + id(tk.ID) + `"]')`
		}},
		{"sprints", "/sprints?project=alpha", func(u *U, _ *service.TaskDTO) string {
			u.sprint("alpha", "Спринт из API", nil)
			return `document.querySelector("#main").textContent.includes("Спринт из API")`
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			uiTest(t, func(u *U) {
				u.project("alpha", "Альфа")
				base := u.task("alpha", "Уже была", map[string]any{"status": "in_progress"})
				u.login()
				u.open(strings.ReplaceAll(c.path, "{id}", id(base.ID)))
				u.refreshMark()
				u.waitFor("изменение появилось без перехода", c.change(u, base), refreshWait())
				u.waitRefreshed(c.name)
				if u.jsBool(`!!document.getElementById("stale") && !document.getElementById("stale").hidden`) {
					u.Errorf("на чистой странице пометка «не обновляется»")
				}
			})
		})
	}
}

// два пропущенных тика — пометка «не обновляется»
func TestBrowserAutoRefreshKeepsTypedFormBOARD27(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		sp := u.sprint("alpha", "Исходный", nil)
		u.login()
		u.open("/sprints?project=alpha")
		cf := `form[data-sprint-edit="` + id(sp.ID) + `"] `
		u.click(`button[data-sprint-edit-open="` + id(sp.ID) + `"]`)
		u.fill(cf+"input[name=name]", "Имя не пропадёт")
		u.fill(cf+"input[name=capacity]", "21")
		u.js("document.activeElement.blur()", nil)
		u.task("alpha", "Задача из API", nil)

		u.waitFor("пометка «не обновляется»", `!!document.getElementById("stale") && !document.getElementById("stale").hidden`, refreshWait())
		if v := u.jsStr(`document.querySelector(` + jsq(cf+"input[name=name]") + `).value`); v != "Имя не пропадёт" {
			u.Fatalf("набранное имя стёрто: %q", v)
		}
		if u.jsBool(`document.querySelector("#main").textContent.includes("Задача из API")`) {
			u.Errorf("страница перечитана при несохранённом вводе")
		}
		u.refreshMark()
		u.click("#stale")
		u.wait("перечитана по кнопке", `!document.querySelector("#main [data-qa-stale]")`)
		u.wait("новые данные", `document.querySelector("#main").textContent.includes("Задача из API")`)
		for name, want := range map[string]string{"name": "Имя не пропадёт", "capacity": "21"} {
			if v := u.jsStr(`document.querySelector(` + jsq(cf+"[name="+name+"]") + `).value`); v != want {
				u.Errorf("после перечитывания по кнопке %s = %q", name, v)
			}
		}

		u.click(cf + "button")
		u.waitToast("Sprint saved", false)
		if s := u.getSprint(sp.ID); s.Name != "Имя не пропадёт" {
			u.Fatalf("спринт сохранён не с набранным: %+v", s)
		}
	})
}

func TestBrowserAutoRefreshAfterActionBOARD40(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "Двигаем", map[string]any{"status": "in_progress"})
		u.login()
		u.open("/?project=alpha")
		u.setValue(`select[data-status-of="`+id(tk.ID)+`"]`, "waiting_owner")
		u.waitToast("State changed", false)
		// фокус на списке после действия держит автообновление — отдельный баг, TestBrowserAutoRefreshAfterSelectFocus
		u.wait("перечитано после действия", `!document.querySelector("select[data-status-of]").hasAttribute("aria-busy")`)
		u.click("footer.foot")
		u.refreshMark()
		u.waitRefreshed("доска после смены статуса")
		if u.jsBool(`document.querySelector("#dlg-issue").open`) {
			u.Errorf("диалог «New issue» открылся сам после действия")
		}

		u.click("#main [data-new=issue]:not([data-parent])")
		u.fill("#dlg-issue input[name=title]", "Из быстрой формы")
		u.click("#dlg-issue button.primary")
		u.waitToast("Created", false)
		u.wait("диалог закрыт", `!document.querySelector("#dlg-issue").open`)
		u.js(`document.activeElement && document.activeElement.blur()`, nil)
		u.refreshMark()
		u.waitRefreshed("доска после создания")
	})
}

func TestBrowserAutoRefreshAfterSelectFocus(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "Двигаем", map[string]any{"status": "in_progress"})
		u.login()
		u.open("/?project=alpha")
		u.setValue(`select[data-status-of="`+id(tk.ID)+`"]`, "waiting_owner")
		u.waitToast("State changed", false)
		u.wait("перечитано после действия", `!document.querySelector("select[data-status-of]").hasAttribute("aria-busy")`)
		fresh := u.task("alpha", "Новая от агента", map[string]any{"status": "in_progress"})
		u.waitFor("доска обновилась, пока фокус на списке статуса", `!!document.querySelector('`+cardSel(fresh.ID)+`')`, refreshWait())
		if u.jsBool(`!!document.getElementById("stale") && !document.getElementById("stale").hidden`) {
			u.Errorf("пометка «unsaved input», хотя ничего не набрано")
		}
	})
}

func TestBrowserPriorityChipBOARD32(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "Важная", map[string]any{"priority": "P2"})
		u.project("old", "Архивный")
		ro := u.task("old", "Только читать", map[string]any{"priority": "P3"})
		u.api("POST", "/api/projects/old/archive", map[string]any{"confirm": true}, nil)
		u.login()
		u.open("/browse/" + id(tk.ID))
		row := ".yt-fields .fr[data-field=priority]"
		if v := u.text(row + " .prio"); v != "P2" {
			u.Fatalf("приоритет в панели: %q", v)
		}
		u.clickUntil(row, "выбор приоритета", `document.querySelector(`+jsq(row+" .yt-pop .opt[data-value=P0]")+`)`)
		u.click(row + " .yt-pop .opt[data-value=P0]")
		u.waitToast("Priority: P0", false)
		u.wait("после перечитывания P0", `document.querySelector(`+jsq(row+" .prio")+`).textContent.trim() === "P0"`)
		if p := u.get(tk.ID).Priority; p != 0 {
			u.Errorf("приоритет на сервере P%d", p)
		}
		u.viewport(390, 844)
		u.point(row) // виден и не перекрыт на телефоне
		u.viewport(1440, 900)

		u.open("/browse/" + id(ro.ID))
		if u.count(row+"[tabindex]") != 0 {
			u.Errorf("у задачи архивного проекта приоритет правится")
		}
		if txt := u.text(row + " .prio"); txt != "P3" {
			u.Errorf("значок приоритета архивной задачи: %q", txt)
		}
	})
}

func TestBrowserAttachmentUpload(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "С файлами", nil)
		dir := u.t.TempDir()
		png := filepath.Join(dir, "shot.png")
		os.WriteFile(png, []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde\x00\x00\x00\x0cIDATx\x9cc\xf8\xcf\xc0\x00\x00\x03\x01\x01\x00\xc9\xfe\x92\xef\x00\x00\x00\x00IEND\xaeB`\x82"), 0o644)
		txt := filepath.Join(dir, "notes.txt")
		os.WriteFile(txt, []byte("заметки"), 0o644)
		u.login()
		u.open("/browse/" + id(tk.ID))
		u.attach(`input[data-attach="`+id(tk.ID)+`"]`, png, txt)
		u.waitToast("Attached: 2", false)
		u.wait("два файла в списке", `document.querySelectorAll("ul.yt-files li.file").length === 2`)
		u.wait("превью картинки загрузилось", `(() => { const i = document.querySelector("ul.yt-files img.thumb"); return i && i.complete && i.naturalWidth === 1; })()`)
		if !u.jsBool(`[...document.querySelectorAll("ul.yt-files a[download]")].some((a) => a.getAttribute("download") === "notes.txt")`) {
			u.Errorf("текстовый файл не скачивается ссылкой")
		}
		u.click(`button[data-attach-delete][data-name="notes.txt"]`)
		u.waitToast("Attachment deleted", false)
		u.wait("один файл", `document.querySelectorAll("ul.yt-files li.file").length === 1`)
		var list struct {
			Attachments []map[string]any `json:"items"`
		}
		u.api("GET", "/api/tasks/"+id(tk.ID)+"/attachments", nil, &list)
		if len(list.Attachments) != 1 || list.Attachments[0]["name"] != "shot.png" {
			u.Errorf("вложения на сервере: %+v", list.Attachments)
		}
	})
}

func TestBrowserBulkEdit(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.task("alpha", "С меткой", map[string]any{"tags": []string{"bulk-qa"}, "create_labels": true})
		t1 := u.task("alpha", "Первая", map[string]any{"priority": "P3"})
		t2 := u.task("alpha", "Вторая", map[string]any{"priority": "P3"})
		t3 := u.task("alpha", "Третья", map[string]any{"priority": "P3"})
		u.login()
		u.open("/backlog?project=alpha")
		pick := func(id int64) string { return fmt.Sprintf(`li.row[data-id="%d"] input.pick`, id) }
		u.click(pick(t1.ID))
		u.click(pick(t2.ID))
		u.wait("панель выбора", `!document.querySelector("[data-bulk]").hidden && document.querySelector("[data-bulk-count]").textContent.includes("2")`)
		u.click("details.bulk-fields > summary")
		u.setValue("form[data-bulk-fields] select[name=priority]", "P1")
		u.fill("form[data-bulk-fields] input[name=add_labels]", "bulk-qa")
		u.click("form[data-bulk-fields] button")
		u.waitToast("Changed: 2", false)
		for _, x := range []*service.TaskDTO{t1, t2} {
			g := u.get(x.ID)
			if g.Priority != 1 || len(g.Tags) != 1 || g.Tags[0] != "bulk-qa" {
				u.Errorf("#%d после массовой правки: P%d %v", x.ID, g.Priority, g.Tags)
			}
		}
		if g := u.get(t3.ID); g.Priority != 3 || len(g.Tags) != 0 {
			u.Errorf("невыбранная #%d задета: P%d %v", t3.ID, g.Priority, g.Tags)
		}
		if d := u.dialogs(); len(d) == 0 || !strings.Contains(d[len(d)-1], "Change 2 issues") {
			u.Errorf("массовая правка без подтверждения: %q", d)
		}
		u.wait("выбор снят", `document.querySelectorAll("input.pick:checked").length === 0 && document.querySelector("[data-bulk]").hidden`)

		u.click(pick(t1.ID))
		u.click(pick(t3.ID))
		// тост прошлой правки ещё на экране: без очистки ожидание сработает на нём
		u.js(`document.getElementById("toast").textContent = ""`, nil)
		u.setValue("[data-bulk-select]", "status:in_progress")
		u.click("[data-bulk-apply]")
		u.waitToast("Changed: 2", false)
		for _, x := range []*service.TaskDTO{t1, t3} {
			if st := u.get(x.ID).Status; st != "in_progress" {
				u.Errorf("#%d после пакетной смены статуса: %q", x.ID, st)
			}
		}
	})
}

func TestBrowserSearchJQL(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		bug := u.task("alpha", "Ошибка входа", map[string]any{"type": "bug", "priority": "P0", "status": "in_progress"})
		other := u.task("alpha", "Обычная задача", map[string]any{"status": "in_progress"})
		u.login()
		u.open("/search")
		u.fill("#jql", "project = alpha AND type = bug")
		u.nav(func() { u.click("form.yt-qrow button.yt-btn.primary") })
		u.wait("найден баг", `!!document.querySelector('tr.yt-row[data-id="`+id(bug.ID)+`"]')`)
		if u.count(`tr.yt-row[data-id="`+id(other.ID)+`"]`) != 0 {
			u.Errorf("в результатах лишняя задача")
		}

		u.clickUntil(`[data-new=filter]`, "диалог фильтра", `document.querySelector("#dlg-filter").open`)
		if v := u.jsStr(`document.querySelector("#dlg-filter textarea[name=jql]").value`); v != "project = alpha AND type = bug" {
			u.Errorf("запрос в диалоге %q", v)
		}
		u.fill(`#dlg-filter input[name=name]`, "Мои баги")
		u.click(`#dlg-filter button.primary`)
		u.waitToast("Filter saved", false)
		if strings.Contains(u.url(), "filter=") {
			u.Errorf("сохранение увело со страницы: %s", u.url())
		}
		u.wait("фильтр виден в списке", `[...document.querySelectorAll("select[data-filter-pick] option")].some((o) => o.textContent.includes("Мои баги"))`)

		u.open("/search")
		u.fill("#jql", "project = = alpha")
		u.click("form.yt-qrow button.yt-btn.primary")
		u.wait("ошибка запроса видна", `!!document.querySelector(".jql-err.pinned:not([hidden])") && location.search === ""`)

		u.open("/?project=alpha")
		u.fill("header form.search input", "Ошибка")
		u.nav(func() { u.key("Enter") })
		u.wait("доска по запросу", `!!document.querySelector('`+cardSel(bug.ID)+`') && !document.querySelector('`+cardSel(other.ID)+`')`)
	})
}

func (u *U) keyRaw(key, code string, vk int) {
	for _, typ := range []string{"keyDown", "keyUp"} {
		p := map[string]any{"type": typ, "key": key, "code": code, "windowsVirtualKeyCode": vk}
		if typ == "keyDown" {
			p["text"] = key
		}
		if err := u.p.call(u.ctx, "Input.dispatchKeyEvent", p, nil); err != nil {
			u.Fatalf("клавиша %s: %v", key, err)
		}
	}
}

func TestBrowserHotkeys(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		var ids []int64
		for _, n := range []string{"Первая", "Вторая", "Третья"} {
			ids = append(ids, u.task("alpha", n, map[string]any{"status": "in_progress"}).ID)
		}
		u.login()
		u.open("/?project=alpha")
		u.js("document.activeElement && document.activeElement.blur()", nil)

		u.key("?")
		u.wait("подсказка открыта", `!!document.getElementById("keys-help")`)
		u.key("?")
		u.wait("подсказка закрыта", `!document.getElementById("keys-help")`)
		u.key("?")
		u.key("Escape")
		u.wait("Esc закрыл подсказку", `!document.getElementById("keys-help")`)

		u.key("/")
		u.wait("фокус в поиске", `document.activeElement === document.querySelector("header form.search input")`)
		u.key("j")
		if v := u.jsStr(`document.querySelector("header form.search input").value`); v != "j" {
			u.Errorf("в поле поиска j — не буква: %q", v)
		}
		if u.count(".kb-cur") != 0 {
			u.Errorf("j в поле ввода сдвинул выбор")
		}
		u.key("Escape")
		u.wait("Esc снял фокус", `document.activeElement !== document.querySelector("header form.search input")`)

		cur := `(() => { const c = document.querySelector(".kb-cur"); const a = c && c.querySelector("a.tid"); return a ? a.getAttribute("href") : ""; })()`
		u.key("j")
		first := u.jsStr(cur)
		u.key("j")
		second := u.jsStr(cur)
		u.keyRaw("л", "KeyK", 75) // k на русской раскладке
		back := u.jsStr(cur)
		if first == "" || second == "" || first == second || back != first {
			u.Errorf("j/k: %q → %q → %q", first, second, back)
		}
		u.nav(func() { u.key("Enter") })
		if got := u.url(); got != first {
			u.Errorf("Enter открыл %q, выбрана %q", got, first)
		}

		u.open("/?project=alpha")
		u.js("document.activeElement && document.activeElement.blur()", nil)
		for _, c := range []struct{ key, path string }{
			{"s", "/sprints?project=alpha"}, {"b", "/"}, {"l", "/backlog"}, {"f", "/search"}, {"d", "/dashboard"},
		} {
			u.nav(func() { u.key("g"); u.key(c.key) })
			if got := u.url(); got != c.path {
				u.Errorf("g %s: %q, ждали %q", c.key, got, c.path)
			}
			u.js("document.activeElement && document.activeElement.blur()", nil)
		}
	})
}

func TestBrowserBoardLayout1440(t *testing.T) {
	uiTest(t, func(u *U) {
		legacyStandardWorkflow(t, u.st) // колонка общей доски берёт цвет у первого процесса с таким ключом
		wf := u.workflow("Широкий", wideStatuses, nil)
		u.projectWithWorkflow("wide", "Широкий проект", wf)
		for _, st := range []string{"ready", "review", "verify", "done"} {
			u.task("wide", "Карточка "+st, map[string]any{"status": st})
		}
		for i := 1; i <= 20; i++ { // чтобы доске было куда листаться вниз
			u.task("wide", fmt.Sprintf("В работе %d", i), map[string]any{"status": "doing"})
		}
		u.login()
		u.viewport(1100, 900) // колонки сжимаются до 112px: окно уже, чтобы доске было куда листаться
		u.open("/?project=wide")
		var m struct {
			Cols, InnerW, InnerH, DocW, DocH, BoardScrollW, BoardClientW, BoardScrollH, BoardClientH int
			BoardBottom, BoardRight, LastRight, PageScrollX                                          float64
			HeadOffset                                                                               float64
		}
		u.js(`(() => { const b = document.querySelector(".board"); const cols = b.querySelectorAll(".col");
  const r = {Cols: cols.length, InnerW: innerWidth, InnerH: innerHeight, DocW: document.documentElement.scrollWidth, DocH: document.documentElement.scrollHeight,
    BoardScrollW: b.scrollWidth, BoardClientW: b.clientWidth, BoardScrollH: b.scrollHeight, BoardClientH: b.clientHeight,
    BoardBottom: b.getBoundingClientRect().bottom};
  scrollTo(100000, 0); r.PageScrollX = scrollX; scrollTo(0, 0);
  b.scrollLeft = 100000; r.LastRight = cols[cols.length - 1].getBoundingClientRect().right; r.BoardRight = b.getBoundingClientRect().right; b.scrollLeft = 0;
  b.scrollTop = 300; const h = b.querySelector('.colh[data-col="doing"]');
  r.HeadOffset = h.getBoundingClientRect().top - b.getBoundingClientRect().top; b.scrollTop = 0;
  return r; })()`, &m)
		if m.Cols != 8 {
			u.Errorf("колонок %d, ждали 8", m.Cols)
		}
		if m.DocW > m.InnerW+1 || m.PageScrollX != 0 {
			u.Errorf("страница едет вбок: ширина документа %d при окне %d, scrollX %v", m.DocW, m.InnerW, m.PageScrollX)
		}
		if m.DocH > m.InnerH+1 {
			u.Errorf("страница доски листается вниз (%d > %d): листаться должна доска", m.DocH, m.InnerH)
		}
		if m.BoardScrollW <= m.BoardClientW {
			u.Errorf("доска не прокручивается вбок: %d/%d", m.BoardScrollW, m.BoardClientW)
		}
		if m.BoardScrollH <= m.BoardClientH {
			u.Errorf("длинная колонка не листается внутри доски: %d/%d", m.BoardScrollH, m.BoardClientH)
		}
		if m.BoardBottom > float64(m.InnerH)+1 || m.BoardBottom < float64(m.InnerH)-80 {
			u.Errorf("низ доски (и её полоса) на %v при окне %d — не у нижнего края", m.BoardBottom, m.InnerH)
		}
		if m.LastRight > m.BoardRight+1 {
			u.Errorf("последняя колонка не достаётся прокруткой доски: правый край %v, доска до %v", m.LastRight, m.BoardRight)
		}
		if m.HeadOffset < -1 || m.HeadOffset > 3 {
			u.Errorf("заголовок колонки не липнет к верху доски: смещение %v после прокрутки вниз", m.HeadOffset)
		}

		u.js(`(() => { const b = document.querySelector(".board"); b.scrollLeft = 200; b.scrollTop = 150; })()`, nil)
		before := u.jsStr(`(() => { const b = document.querySelector(".board"); return b.scrollLeft + "," + b.scrollTop; })()`)
		u.refreshMark()
		fresh := u.task("wide", "Новая от агента", map[string]any{"status": "ready"})
		u.waitFor("новая карточка", `!!document.querySelector('`+cardSel(fresh.ID)+`')`, refreshWait())
		u.waitRefreshed("доска")
		if after := u.jsStr(`(() => { const b = document.querySelector(".board"); return b.scrollLeft + "," + b.scrollTop; })()`); after != before {
			u.Errorf("автообновление сдвинуло доску: было %s, стало %s", before, after)
		}

		colColors := func() map[string]string {
			var got map[string]string
			u.js(`Object.fromEntries([...document.querySelectorAll(".board .colh")].map((c) => [c.dataset.col, getComputedStyle(c).borderTopColor]))`, &got)
			return got
		}
		got := colColors()
		for _, s := range wideStatuses {
			if s.Category == "backlog" || s.Category == "cancelled" {
				continue
			}
			if got[s.Key] != rgb(s.Color) {
				u.Errorf("колонка %s: цвет %q, ждали %s (%s)", s.Key, got[s.Key], s.Color, rgb(s.Color))
			}
		}

		u.open("/")
		got = colColors()
		for _, s := range wideStatuses {
			if s.Category == "backlog" || s.Category == "cancelled" {
				continue
			}
			if got[s.Key] != rgb(s.Color) {
				u.Errorf("общая доска, колонка %s: цвет %q, ждали %s", s.Key, got[s.Key], rgb(s.Color))
			}
		}
		var heads []string
		u.js(`[...document.querySelectorAll(".board .colh")].map((h) => getComputedStyle(h).backgroundImage + getComputedStyle(h).backgroundColor)`, &heads)
		if len(heads) > 2 && heads[0] == heads[1] && heads[1] == heads[2] {
			u.Errorf("заголовки колонок общей доски одного цвета: %q", heads)
		}
	})
}

func TestBrowserBoardMobile390(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Широкий", wideStatuses, nil)
		u.projectWithWorkflow("wide", "Широкий проект", wf)
		u.task("wide", "Карточка", map[string]any{"status": "ready"})
		u.login()
		u.viewport(390, 844)
		if err := u.p.call(u.ctx, "Emulation.setTouchEmulationEnabled", map[string]any{"enabled": true, "maxTouchPoints": 1}, nil); err != nil {
			u.Fatalf("касания: %v", err)
		}
		u.open("/?project=wide")
		var m struct {
			InnerW, DocW, BoardScroll, BoardClient int
			Snap                                   string
			ColW                                   float64
		}
		u.js(`(() => { const b = document.querySelector(".board"); const cols = b.querySelectorAll(".col");
  return {InnerW: innerWidth, DocW: document.documentElement.scrollWidth, BoardScroll: b.scrollWidth, BoardClient: b.clientWidth,
    Snap: getComputedStyle(b).scrollSnapType, ColW: cols[0].getBoundingClientRect().width}; })()`, &m)
		if m.DocW > m.InnerW+1 {
			u.Errorf("страница на телефоне едет вбок: %d > %d", m.DocW, m.InnerW)
		}
		if m.BoardScroll <= m.BoardClient || !strings.Contains(m.Snap, "x") || !strings.Contains(m.Snap, "mandatory") {
			u.Errorf("доска не листается колонками: scroll %d/%d, snap %q", m.BoardScroll, m.BoardClient, m.Snap)
		}
		if r := m.ColW / float64(m.InnerW); r < 0.75 || r > 0.95 {
			u.Errorf("колонка на телефоне %v px из %d (%.0f%%), ждали около 86%%", m.ColW, m.InnerW, r*100)
		}
		var pt struct{ X, Y float64 }
		u.js(`(() => { const r = document.querySelector(".board .colh").getBoundingClientRect(); return {X: r.left + r.width * 0.8, Y: r.top + r.height / 2}; })()`, &pt)
		u.swipe(pt.X, pt.Y, -250)
		u.wait("доска пролистана", `document.querySelector(".board").scrollLeft > 0`)
		u.wait("встала на колонку", `(() => { const b = document.querySelector(".board"); const edge = b.getBoundingClientRect().left + (parseFloat(getComputedStyle(b).scrollPaddingLeft) || 0);
  return [...b.querySelectorAll(".col")].some((c) => Math.abs(c.getBoundingClientRect().left - edge) < 3); })()`)
		if u.jsInt("scrollX") != 0 {
			u.Errorf("свайп по доске сдвинул страницу")
		}
	})
}

func TestBrowserSprintPickerDOSKA46(t *testing.T) {
	uiTest(t, func(u *U) {
		f := store.DoskaFlow()
		wf := u.workflow(f.Name, f.Statuses, f.Transitions)
		u.projectWithWorkflow("alpha", "Alpha", wf)
		u.project("beta", "Beta")
		old := u.sprint("alpha", "Old sprint", nil)
		u.startSprint(old.ID)
		u.api("POST", "/api/sprints/"+id(old.ID)+"/complete", map[string]any{"move_to": "backlog"}, nil)
		cur := u.sprint("alpha", "Sprint 4", nil)
		u.startSprint(cur.ID)
		u.sprint("alpha", "Sprint 6", map[string]any{"start_date": "2027-01-10"})
		u.sprint("alpha", "Sprint 5", map[string]any{"start_date": "2026-12-20"})
		tk := u.task("alpha", "Pick me", nil)
		wip := u.task("alpha", "Started", map[string]any{"sprint": cur.ID, "status": "in_progress"})
		lone := u.task("beta", "No sprints here", nil)
		u.login()

		u.open("/backlog")
		row := `li.row[data-id="` + id(tk.ID) + `"] `
		if got := u.text(row + ".quick-sprint"); !strings.Contains(got, "→ Sprint 4") {
			u.Errorf("кнопка в один щелчок: %q", got)
		}
		if got := u.text(`li.row[data-id="` + id(lone.ID) + `"] .quick-sprint`); !strings.Contains(got, "→ Sprint 4") {
			u.Errorf("кнопка у задачи другого проекта: %q", got)
		}
		open := func() {
			u.click(row + "[data-sprint-pick]")
			u.wait("выбор открыт, фокус в поиске", `!!document.activeElement && document.activeElement.matches(".combo input[role=combobox]")`)
		}
		open()
		if g := u.jsStr(`[...document.querySelectorAll(".combo .combo-group")].map((g) => g.textContent).join(",")`); g != "Active,Planned" {
			u.Errorf("группы: %q", g)
		}
		if n := u.jsStr(`[...document.querySelectorAll(".combo [role=option] > span")].map((o) => o.textContent).join(",")`); n != "Sprint 4,Sprint 5,Sprint 6,Next sprint" {
			u.Errorf("варианты: %q", n)
		}
		u.key("Escape")
		u.wait("Esc: закрыт, фокус на кнопке", `!document.querySelector(".combo") && document.activeElement.matches(`+jsq(row+"[data-sprint-pick]")+`)`)

		open()
		if err := u.p.call(u.ctx, "Input.insertText", map[string]any{"text": "spr"}, nil); err != nil {
			u.Fatalf("ввод: %v", err)
		}
		u.key("ArrowDown")
		u.wait("выбран Sprint 5", `document.querySelector(".combo [aria-selected=true] > span").textContent === "Sprint 5"`)
		u.key("Enter")
		u.waitToast("→ Sprint 5 (Backlog → To Do)", false)
		if got := u.get(tk.ID); got.SprintName != "Sprint 5" || got.Status != "ready" {
			u.Errorf("после выбора: %s %s", got.SprintName, got.Status)
		}
		u.wait("Undo в тосте", `!!document.querySelector("#toast .toast-undo")`)
		u.click("#toast .toast-undo")
		u.waitToast("Undone", false)
		if got := u.get(tk.ID); got.SprintID != nil || got.Status != "backlog" {
			u.Errorf("после Undo: %v %s", got.SprintID, got.Status)
		}

		u.click(row + ".quick-sprint")
		u.waitToast("→ Sprint 4", false)
		if got := u.get(tk.ID); got.SprintName != "Sprint 4" || got.Status != "ready" {
			u.Errorf("один щелчок: %s %s", got.SprintName, got.Status)
		}

		if code, body := u.apiStatus("PATCH", "/api/tasks/"+id(wip.ID), map[string]any{"sprint": ""}); code != 400 || !strings.Contains(string(body), "move it to To Do first") {
			u.Errorf("снятие начатой: %d %s", code, body)
		}
		if got := u.get(wip.ID); got.SprintName != "Sprint 4" || got.Status != "in_progress" {
			u.Errorf("начатая после отказа: %s %s", got.SprintName, got.Status)
		}
	})
}

func TestBrowserSprintRemoveStartedDOSKA58(t *testing.T) {
	uiTest(t, func(u *U) {
		f := store.DoskaFlow()
		f.Statuses[1].Queue = true
		f.Statuses = append(f.Statuses, workflow.WStatus{Key: "qa", Label: "Testing", Category: "active"})
		f.Transitions = append(f.Transitions, workflow.Transition{From: "review", To: "qa"}, workflow.Transition{From: "qa", To: "done"})
		wf := u.workflow(f.Name, f.Statuses, f.Transitions)
		u.projectWithWorkflow("alpha", "Alpha", wf)
		cur := u.sprint("alpha", "Sprint 1", nil)
		u.startSprint(cur.ID)
		ready := u.task("alpha", "Waiting", map[string]any{"sprint": cur.ID})
		u.login()
		row := ".fr[data-field=sprint]"
		openSprint := func() {
			u.click(row)
			u.wait("выбор спринта", `document.querySelector(`+jsq(row+" .yt-pop .opt")+`)`)
		}
		for _, st := range []string{"in_progress", "review", "qa"} {
			tk := u.task("alpha", "Started "+st, map[string]any{"sprint": cur.ID, "status": "in_progress"})
			for _, hop := range []string{"review", "qa"} {
				if st == "in_progress" {
					break
				}
				u.api("PATCH", "/api/tasks/"+id(tk.ID), map[string]any{"status": hop}, nil)
				if hop == st {
					break
				}
			}
			u.open("/browse/" + id(tk.ID))
			openSprint()
			if !u.jsBool(`(() => { const p = document.querySelector(` + jsq(row+" .yt-pop") + `); const n = p.querySelector(".note[data-blocked]"); return !p.querySelector('.opt[data-value=""]') && !!n && n.textContent.includes("Move it to To Do first"); })()`) {
				u.Errorf("%s: «убрать из спринта» не отключено или без подсказки", st)
			}
			u.key("Escape")
		}
		u.open("/browse/" + id(ready.ID))
		openSprint()
		if u.count(row+` .yt-pop .opt[data-value=""]`) != 1 || u.count(row+" .yt-pop .note[data-blocked]") != 0 {
			u.Errorf("у To Do «убрать из спринта» должно работать")
		}
		u.click(row + ` .yt-pop .opt[data-value=""]`)
		u.wait("снят со спринта", `document.querySelector(`+jsq(row+" .v")+`).textContent.trim() === "—"`)
		if got := u.get(ready.ID); got.SprintID != nil || got.Status != "backlog" {
			u.Errorf("после снятия: %v %s", got.SprintID, got.Status)
		}
	})
}

func TestBrowserBrowseURLsDOSKA47(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		tk := u.task("alpha", "Открываемая", nil)
		u.login()
		u.open("/backlog?project=alpha")
		u.wait("строка в бэклоге", `!!document.querySelector("a.title")`)
		u.nav(func() { u.click("a.title") })
		want := "/browse/" + u.get(tk.ID).Key
		u.wait("адрес по ключу", `location.pathname === `+jsq(want))
		u.wait("страница задачи", `document.querySelector("h1.yt-summary").textContent.includes("Открываемая")`)
		u.open("/t/" + id(tk.ID))
		u.wait("закладка /t/ ведёт на ключ", `location.pathname === `+jsq(want))
	})
}
