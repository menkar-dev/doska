//go:build ui

package main

// UI-регрессия доски (DOSKA-42): сценарии владельца в headless Chrome и
// тесты на каждый найденный в интерфейсе баг. Обвязка — ui_harness_test.go,
// клиент CDP — ui_cdp_test.go. Запуск: scripts/ui-test.sh (README, «UI-тесты»).
//
// Тест на баг называется по ключу карточки (…BOARD35), чтобы его можно было
// позвать одного: scripts/ui-test.sh -run BOARD35.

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
)

// ---------- данные ----------

// strictStatuses — процесс с ограниченными переходами:
// new → doing → review → shipped, review → doing, new/doing → dropped.
var strictStatuses = []WStatus{
	{Key: "new", Label: "Новая", Category: "backlog", Color: "#868e96"},
	{Key: "doing", Label: "Делаем", Category: "active", Color: "#3b5bdb"},
	{Key: "review", Label: "Ревью", Category: "waiting", Color: "#b54708"},
	{Key: "shipped", Label: "Выкачено", Category: "done", Color: "#2b8a3e"},
	{Key: "dropped", Label: "Брошено", Category: "cancelled", Color: "#adb5bd"},
}

var strictTransitions = []Transition{
	{"new", "doing"}, {"doing", "review"}, {"review", "doing"}, {"review", "shipped"},
	{"new", "dropped"}, {"doing", "dropped"},
}

// wideStatuses — восемь колонок на доске проекта: на 1440 они не влезают.
var wideStatuses = []WStatus{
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

// rgb — #rrggbb в виде, в каком его отдаёт getComputedStyle.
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

// ---------- задачи ----------

// Создание из «+ Новая задача» на доске: задача в бэклоге с заданными
// полями, форма очищена.
func TestBrowserCreateTask(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.login()
		u.open("/?project=alpha")
		u.click("details.quick > summary")
		u.wait("форма раскрыта", `document.querySelector("details.quick").open`)
		f := `details.quick form[data-form=create] `
		u.fill(f+"input[name=title]", "Новая из интерфейса")
		u.setValue(f+"select[name=type]", "bug")
		u.setValue(f+"select[name=project]", "alpha")
		u.setValue(f+"select[name=priority]", "P1")
		u.setValue(f+"select[name=estimate]", "3")
		u.click(f + "button")
		u.waitToast("Created", false)
		u.wait("заголовок очищен", `document.querySelector(`+jsq(f+"input[name=title]")+`).value === ""`)

		var list struct{ Tasks []Task }
		u.api("GET", "/api/tasks?backlog=1&project=alpha", nil, &list)
		if len(list.Tasks) != 1 {
			u.Fatalf("в бэклоге alpha %d задач, ждали 1", len(list.Tasks))
		}
		tk := list.Tasks[0]
		if tk.Title != "Новая из интерфейса" || tk.Type != "bug" || tk.Priority != 1 || tk.Points == nil || *tk.Points != 3 || tk.Category != "backlog" {
			u.Errorf("создана не такая: %+v", tk)
		}
		u.wait("счётчик бэклога на доске", `document.querySelector("[data-backlog-panel] .colh .n").textContent.includes("1 issue")`)
		u.open("/backlog?project=alpha")
		u.wait("задача в бэклоге", `!!document.querySelector('li.row[data-id="`+id(tk.ID)+`"]')`)
	})
}

// Правка всех полей формы задачи (BOARD-16: незнакомое или потерянное поле
// молча не сохранялось). Каждое поле доезжает до сервера, метка заводится
// по подтверждению; подзадача из формы задачи получает родителя.
func TestBrowserEditTaskAllFieldsBOARD16(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "Старое имя", map[string]any{"priority": "P2"})
		u.login()
		u.open("/browse/" + id(tk.ID))
		// Форма «Изменить» ушла (DOSKA-54/55): поля правятся в панели справа,
		// заголовок, описание и ссылки — на месте.
		u.click("h1.yt-summary")
		u.wait("заголовок в правке", `document.querySelector("[data-inline-input=title]")`)
		u.js(`document.querySelector("[data-inline-input=title]").select()`, nil)
		u.typeText("Новое имя")
		u.key("Enter")
		u.waitToast("Summary saved", false)
		u.click(".yt-desc")
		u.wait("описание в правке", `document.querySelector("textarea[data-inline-input=description]")`)
		u.typeText("Описание **жирное**")
		u.ctrlEnter()
		u.waitToast("Description saved", false)
		u.click("[data-add-refs]")
		u.wait("ссылки в правке", `document.querySelector("textarea[data-inline-input=refs]")`)
		u.typeText("qa/ui-suite")
		u.ctrlEnter()
		u.waitToast("References saved", false)
		pick := func(field, value, toast string) {
			row := ".fr[data-field=" + field + "]"
			u.click(row)
			u.wait("выбор "+field, `document.querySelector(`+jsq(row+` .yt-pop .opt[data-value="`+value+`"]`)+`)`)
			u.click(row + ` .yt-pop .opt[data-value="` + value + `"]`)
			u.waitToast(toast, false)
		}
		input := func(field, value, toast string) {
			row := ".fr[data-field=" + field + "]"
			u.click(row)
			u.wait("поле "+field, `document.querySelector(`+jsq(row+" .yt-pop input")+`)`)
			u.setValue(row+" .yt-pop input", value)
			u.click(row + " .yt-pop button.primary")
			u.waitToast(toast, false)
		}
		pick("type", "bug", "Type: ")
		pick("priority", "P0", "Priority: P0")
		u.click(".fr[data-field=assignee]")
		u.fill(".fr[data-field=assignee] .yt-pop .q", "claude-dev")
		u.wait("пункт нового имени", `document.querySelector(".fr[data-field=assignee] .yt-pop .opt.free")`)
		u.key("Enter")
		u.waitToast("Assignee: claude-dev", false)
		// Новая метка — только явным «+ create label»: набранное имя без выбора не заводится.
		u.click(".fr[data-field=tags]")
		u.fill(".fr[data-field=tags] .yt-pop .q", "ui-qa")
		u.wait("пункт новой метки", `document.querySelector(".fr[data-field=tags] .yt-pop .opt.free")`)
		u.key("Enter")
		u.click(".yt-created")
		u.waitToast("Labels: ", false)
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

		// Подзадача из страницы задачи: родитель — эта задача.
		u.click("details.yt-add:has(form[data-parent]) > summary")
		u.fill("form[data-parent] input[name=title]", "Подзадача из интерфейса")
		u.click("form[data-parent] button")
		u.waitToast("Subtask created", false)
		var list struct{ Tasks []Task }
		u.api("GET", "/api/tasks?project=alpha", nil, &list)
		var sub *Task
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

// ---------- статусы ----------

// Смена статуса списком на карточке: карточка уходит в колонку, а
// «+ Новая задача» после действия не раскрывается (BOARD-40).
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
		if u.jsBool(`document.querySelector("details.quick").open`) {
			u.Errorf("«+ Новая задача» раскрылась после смены статуса (BOARD-40)")
		}
	})
}

// dragJS — перетаскивание карточки в колонку событиями HTML5 DnD с общим
// DataTransfer, как у браузера. Возвращает, какие колонки подсветились и
// приняла ли колонка карточку (dragover отменён).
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

// Перетаскивание по матрице переходов: подсвечены только разрешённые
// колонки, в запрещённую карточка не падает и запроса нет; если процесс
// сменился под открытой страницей, отказ сервера виден тостом, карточка
// остаётся где была.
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

		// Агент вернул задачу в «Делаем», пока владелец держит страницу (фокус в
		// поиске — автообновление ждёт). Страница думает, что задача в «Ревью»,
		// и пускает её в «Выкачено»; сервер отказывает — тост с причиной.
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

// ---------- комментарии ----------

// BOARD-35: после отправки поле очищено (и не возвращается автообновлением),
// пустой и пробельный комментарий не уходят, двойной щелчок — один комментарий.
func TestBrowserCommentBOARD35(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "Обсуждаем", nil)
		u.login()
		u.open("/browse/" + id(tk.ID))
		ta := "form[data-form=comment] textarea"
		btn := "form[data-form=comment] button"

		u.click(btn) // пустое поле: required не даёт отправить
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
		// Перечитывание после отправки закончилось (кнопка снова доступна), а
		// отправленный текст в поле не вернулся.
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

// ---------- спринты ----------

// Спринт целиком: создать с именем, взять задачу, переименовать, начать,
// переименовать идущий, завершить — и имя везде новое.
func TestBrowserSprintLifecycle(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "В спринт", map[string]any{"estimate": 3})
		u.login()
		u.open("/sprints?project=alpha")
		cf := "form[data-sprint-create] "
		u.fill(cf+"input[name=name]", "Альфа-1")
		u.fill(cf+"textarea[name=goal]", "Цель спринта")
		u.click(cf + "button")
		u.waitToast("Sprint planned", false)
		u.wait("спринт на странице", `[...document.querySelectorAll("article.sprint h2")].some((h) => h.textContent.includes("Альфа-1"))`)
		u.wait("форма создания очищена", `document.querySelector(`+jsq(cf+"input[name=name]")+`).value === ""`)
		var sps []Sprint
		var resp struct{ Sprints []Sprint }
		u.api("GET", "/api/sprints", nil, &resp)
		sps = resp.Sprints
		if len(sps) != 1 || sps[0].Name != "Альфа-1" || sps[0].Goal != "Цель спринта" {
			u.Fatalf("спринты: %+v", sps)
		}
		sp := sps[0].ID

		// DOSKA-46: «→ Sprint N» в строке бэклога спринтов вместо списка.
		u.click(`.sprint-backlog [data-sprint-quick="` + id(tk.ID) + `"]`)
		u.waitToast("→ Альфа-1", false)
		u.wait("задача в спринте", `!!document.querySelector('article.sprint[data-sprint="`+id(sp)+`"] li.srow[data-id="`+id(tk.ID)+`"]')`)

		u.answerDialogs("Альфа-2")
		u.click(`button[data-sprint-rename="` + id(sp) + `"]`)
		u.waitToast("Sprint renamed", false)
		u.wait("новое имя", `document.querySelector('article.sprint[data-sprint="`+id(sp)+`"] h2').textContent.includes("Альфа-2")`)

		u.click(`form[data-sprint-start="` + id(sp) + `"] button`)
		u.waitToast("Sprint started", false)
		u.wait("спринт идёт", `!!document.querySelector('article.sprint.active[data-sprint="`+id(sp)+`"]')`)

		u.answerDialogs("Альфа-3")
		u.click(`button[data-sprint-rename="` + id(sp) + `"]`)
		u.waitToast("Sprint renamed", false)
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

// BOARD-21: имя из формы создания сохраняется (а не «Спринт N»); у идущего
// спринта есть правка имени; у запланированного с датой конца — одно поле
// «конец».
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

		u.fill("form[data-sprint-create] input[name=name]", "Мой спринт")
		u.click("form[data-sprint-create] button")
		u.waitToast("Sprint planned", false)
		var resp struct{ Sprints []Sprint }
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
		u.click(a + "details.rel-edit > summary")
		u.fill(a+"form[data-sprint-edit] input[name=name]", "Идущий, правка формой")
		u.click(a + "form[data-sprint-edit] button")
		u.waitToast("Sprint saved", false)
		u.wait("имя идущего из формы", `document.querySelector(`+jsq(a+"h2")+`).textContent.includes("Идущий, правка формой")`)
		if s := u.getSprint(active.ID); s.Name != "Идущий, правка формой" || s.State != "active" {
			u.Errorf("идущий спринт на сервере: %+v", s)
		}
	})
}

// DOSKA-31: спринт один на все проекты. Доска без параметра sprint открывается
// на идущем спринте, фильтр в форме это показывает; при смене проекта шапка
// спринта остаётся (имя то же), а карточки — только выбранного проекта;
// «все спринты» показывает всю доску.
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

// DOSKA-31: общая доска — колонки по статусам, а не по категориям; процессы
// делят ключи статусов, поэтому колонка одна на ключ, у каждой цвет статуса,
// а карточки обоих проектов лежат вместе.
func TestBrowserAllProjectsColumnsByStatusDOSKA31(t *testing.T) {
	uiTest(t, func(u *U) {
		legacyStandardWorkflow(t, u.st) // колонка общей доски берёт цвет у первого процесса с таким ключом
		colorize := func(f *WorkflowInput) {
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
		fa := doskaFlow()
		colorize(&fa)
		fb := doskaFlow()
		fb.Name = "Doska 2"
		colorize(&fb)
		qa := WStatus{Key: "qa", Label: "Testing", Color: "#7048e8", Category: "active"}
		fb.Statuses = append(fb.Statuses[:4], append([]WStatus{qa}, fb.Statuses[4:]...)...)
		fb.Transitions = append(fb.Transitions, Transition{"review", "qa"}, Transition{"qa", "done"})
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
		// qa встала после review — рядом со своим соседом из процесса беты.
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

// BOARD-29: завершение спринта с длинным именем «в новый спринт» не падает
// (имя продолжения укладывается в 60), у закрытого — «сделано из объёма».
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
		u.waitToast("Sprint completed", false)
		u.wait("спринт-продолжение", `[...document.querySelectorAll("article.sprint h2")].some((h) => h.textContent.includes("continued"))`)
		var resp struct{ Sprints []Sprint }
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

// BOARD-33: имя спринта правится ✎ из заголовка — у идущего и у
// запланированного; «Отмена» ничего не шлёт; раскрытая «Изменить» другого
// спринта после действия остаётся раскрытой, а не прыгает к первой.
func TestBrowserSprintRenameFromHeaderBOARD33(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		act := u.sprint("alpha", "Идущий", nil)
		u.startSprint(act.ID)
		p1 := u.sprint("alpha", "План-1", nil)
		p2 := u.sprint("alpha", "План-2", nil)
		u.login()
		u.open("/sprints?project=alpha")
		if n := u.count("button[data-sprint-rename]"); n != 3 {
			u.Errorf("✎ у %d спринтов, ждали у трёх", n)
		}

		u.click(`article[data-sprint="` + id(p2.ID) + `"] details.rel-edit > summary`)
		u.answerDialogs("План-1б")
		u.click(`button[data-sprint-rename="` + id(p1.ID) + `"]`)
		u.waitToast("Sprint renamed", false)
		u.wait("новое имя план-1", `document.querySelector('article[data-sprint="`+id(p1.ID)+`"] h2').textContent.includes("План-1б")`)
		if !u.jsBool(`document.querySelector('article[data-sprint="` + id(p2.ID) + `"] details.rel-edit').open`) {
			u.Errorf("раскрытая «Изменить» второго спринта закрылась после действия")
		}
		if u.jsBool(`document.querySelector('article[data-sprint="` + id(p1.ID) + `"] details.rel-edit').open`) {
			u.Errorf("после действия раскрылась «Изменить» не того спринта")
		}

		u.answerDialogs("Идущий-2")
		u.click(`button[data-sprint-rename="` + id(act.ID) + `"]`)
		u.waitToast("Sprint renamed", false)
		u.wait("новое имя идущего", `document.querySelector("article.sprint.active h2").textContent.includes("Идущий-2")`)

		u.js(`(() => { const t = document.getElementById("toast"); t.className = ""; t.textContent = ""; })()`, nil)
		before := len(u.dialogs())
		u.dismissNextDialog()
		u.click(`button[data-sprint-rename="` + id(act.ID) + `"]`)
		u.never("запрос после «Отмена»", `document.getElementById("toast").classList.contains("show")`, 700*time.Millisecond)
		if len(u.dialogs()) != before+1 {
			u.Errorf("✎ не спросил имя: диалоги %q", u.dialogs())
		}
		if s := u.getSprint(act.ID); s.Name != "Идущий-2" {
			u.Errorf("после «Отмена» имя %q", s.Name)
		}
	})
}

// DOSKA-41: переименованный спринт — новое имя везде после смены проекта:
// в списке фильтра, в шапке доски спринта, на карточках, в бэклоге, в форме
// задачи и в заголовке вкладки; и после «Назад» в браузере.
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

		// Страницы открыты до переименования: доска спринта альфы.
		u.open("/?project=alpha&sprint=active")
		u.wait("шапка со старым именем", `(document.querySelector(".sprint-head") || {textContent: ""}).textContent.includes("Старое имя")`)

		u.open("/sprints?project=alpha")
		u.answerDialogs("Новое имя")
		u.click(`button[data-sprint-rename="` + id(sa.ID) + `"]`)
		u.waitToast("Sprint renamed", false)

		noOld := func(where string) {
			u.wait(where+": новое имя на странице", `document.body.textContent.includes("Новое имя")`)
			if txt := u.jsStr(`document.title + " " + document.body.innerHTML`); strings.Contains(txt, "Старое имя") {
				i := strings.Index(txt, "Старое имя")
				u.Errorf("%s: старое имя на странице: …%s…", where, txt[max(0, i-120):min(len(txt), i+60)])
			}
		}
		// Спринты: в бету и обратно списком проекта.
		u.nav(func() { u.setValue("form.filters select[name=project]", "beta") })
		u.nav(func() { u.setValue("form.filters select[name=project]", "alpha") })
		noOld("спринты после смены проекта")

		// Доска спринта беты → альфа (фильтр active едет с формой).
		u.open("/?project=beta&sprint=active")
		u.nav(func() { u.setValue("form.filters select[name=project]", "alpha") })
		noOld("доска спринта после смены проекта")
		if !strings.Contains(u.text(".sprint-head"), "Новое имя") {
			u.Errorf("шапка доски спринта: %q", u.text(".sprint-head"))
		}
		u.nav(func() { u.js("history.back()", nil) })
		u.nav(func() { u.js("history.forward()", nil) })
		noOld("доска спринта после «Назад» и «Вперёд»")

		// Доска беты → альфа без фильтра спринта; список спринтов в фильтре.
		u.open("/?project=beta")
		u.nav(func() { u.setValue("form.filters select[name=project]", "alpha") })
		noOld("доска альфы после смены проекта")
		if opts := u.jsStr(`[...document.querySelectorAll("form.filters select[name=sprint] option")].map((o) => o.textContent).join("|")`); !strings.Contains(opts, "Новое имя") {
			u.Errorf("в фильтре спринта нет нового имени: %q", opts)
		}
		// Бэклог беты → альфа.
		u.open("/backlog?project=beta")
		u.nav(func() { u.setValue("form.filters select[name=project]", "alpha") })
		noOld("бэклог альфы после смены проекта")
		// Общая доска и страница задачи.
		u.open("/")
		noOld("общая доска")
		u.open("/browse/" + id(ta.ID))
		noOld("страница задачи")

		// Страница открыта, спринт переименовали в другом месте (вкладка, агент):
		// доска спринта и бэклог подхватывают имя автообновлением.
		for _, path := range []string{"/?project=alpha&sprint=" + id(sa.ID), "/backlog?project=alpha"} {
			u.open(path)
			u.wait(path+": имя до переименования", `document.body.textContent.includes("Новое имя")`)
			u.api("PATCH", "/api/sprints/"+id(sa.ID), map[string]any{"name": "Третье имя"}, nil)
			u.waitFor(path+": новое имя без перехода", `document.querySelector("#main").textContent.includes("Третье имя") && !document.querySelector("#main").textContent.includes("Новое имя")`, refreshWait())
			u.api("PATCH", "/api/sprints/"+id(sa.ID), map[string]any{"name": "Новое имя"}, nil)
		}
	})
}

// ---------- автообновление ----------

// BOARD-40: каждая страница со списками перечитывается сама, пока владелец
// ничего не набирает: данные, изменённые через API, появляются без перехода.
func TestBrowserAutoRefreshPagesBOARD40(t *testing.T) {
	type pageCase struct {
		name, path string
		// change меняет данные через API; возвращает условие JS «изменение видно».
		change func(u *U, base *Task) string
	}
	cases := []pageCase{
		{"board", "/?project=alpha", func(u *U, _ *Task) string {
			tk := u.task("alpha", "Появилась на доске", map[string]any{"status": "in_progress"})
			return `!!document.querySelector('` + cardSel(tk.ID) + `')`
		}},
		{"backlog", "/backlog?project=alpha", func(u *U, _ *Task) string {
			tk := u.task("alpha", "Появилась в бэклоге", nil)
			return `!!document.querySelector('li.row[data-id="` + id(tk.ID) + `"]')`
		}},
		{"task", "/browse/{id}", func(u *U, base *Task) string {
			u.api("POST", "/api/tasks/"+id(base.ID)+"/comments", map[string]any{"text": "Комментарий агента"}, nil)
			return `document.querySelector("ol.entries").textContent.includes("Комментарий агента")`
		}},
		{"search", "/search?jql=" + url.QueryEscape("project = alpha"), func(u *U, _ *Task) string {
			tk := u.task("alpha", "Появилась в поиске", nil)
			return `!!document.querySelector('tr.yt-row[data-id="` + id(tk.ID) + `"]')`
		}},
		{"sprints", "/sprints?project=alpha", func(u *U, _ *Task) string {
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

// BOARD-27: набранное в форме не стирается автообновлением; два пропущенных
// тика — пометка «не обновляется»; её кнопка перечитывает страницу, сохраняя
// ввод; после отправки форма пустая и пустой остаётся.
func TestBrowserAutoRefreshKeepsTypedFormBOARD27(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.login()
		u.open("/sprints?project=alpha")
		cf := "form[data-sprint-create] "
		u.fill(cf+"input[name=name]", "Имя не пропадёт")
		u.fill(cf+"textarea[name=goal]", "Цель тоже")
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
		for name, want := range map[string]string{"name": "Имя не пропадёт", "goal": "Цель тоже"} {
			if v := u.jsStr(`document.querySelector(` + jsq(cf+"[name="+name+"]") + `).value`); v != want {
				u.Errorf("после перечитывания по кнопке %s = %q", name, v)
			}
		}

		u.click(cf + "button")
		u.waitToast("Sprint planned", false)
		var resp struct{ Sprints []Sprint }
		u.api("GET", "/api/sprints", nil, &resp)
		if len(resp.Sprints) != 1 || resp.Sprints[0].Name != "Имя не пропадёт" || resp.Sprints[0].Goal != "Цель тоже" {
			u.Fatalf("спринт заведён не с набранным: %+v", resp.Sprints)
		}
		u.wait("форма очищена", `document.querySelector(`+jsq(cf+"input[name=name]")+`).value === ""`)
		u.refreshMark()
		u.waitRefreshed("после отправки страница снова обновляется")
		if v := u.jsStr(`document.querySelector(` + jsq(cf+"input[name=name]") + `).value`); v != "" {
			u.Errorf("отправленное имя вернулось в форму: %q", v)
		}
	})
}

// BOARD-40: после действия и после отправки «+ Новая задача» форма пустая,
// раскрывашка не открывается сама, а автообновление идёт дальше.
func TestBrowserAutoRefreshAfterActionBOARD40(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "Двигаем", map[string]any{"status": "in_progress"})
		u.login()
		u.open("/?project=alpha")
		u.setValue(`select[data-status-of="`+id(tk.ID)+`"]`, "waiting_owner")
		u.waitToast("State changed", false)
		// Щелчок мимо: фокус на списке после действия держит автообновление —
		// это отдельный баг, его стережёт TestBrowserAutoRefreshAfterSelectFocus.
		u.wait("перечитано после действия", `!document.querySelector("select[data-status-of]").hasAttribute("aria-busy")`)
		u.click("footer.foot")
		u.refreshMark()
		u.waitRefreshed("доска после смены статуса")
		if u.jsBool(`document.querySelector("details.quick").open`) {
			u.Errorf("«+ Новая задача» раскрылась сама после действия")
		}

		u.click("details.quick > summary")
		u.fill("details.quick input[name=title]", "Из быстрой формы")
		u.click("details.quick form button")
		u.waitToast("Created", false)
		u.wait("заголовок очищен", `document.querySelector("details.quick input[name=title]").value === ""`)
		u.js(`document.activeElement && document.activeElement.blur()`, nil)
		u.click("details.quick > summary") // свернуть: пустая форма больше не нужна
		u.refreshMark()
		u.waitRefreshed("доска после создания")
		if v := u.jsStr(`document.querySelector("details.quick input[name=title]").value`); v != "" {
			u.Errorf("отправленный заголовок вернулся в форму: %q", v)
		}
		if u.jsBool(`document.querySelector("details.quick").open`) {
			u.Errorf("«+ Новая задача» раскрылась сама после автообновления")
		}
	})
}

// После смены статуса списком на карточке фокус остаётся на списке (его
// возвращает перечитывание): доска всё равно должна обновляться сама и не
// показывать «unsaved input» — в списке ничего не набрано.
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

// ---------- страница задачи ----------

// BOARD-32: приоритет — в шапке задачи списком, смена сразу; на 390 тоже
// виден; у задачи архивного проекта — просто значок.
func TestBrowserPriorityChipBOARD32(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "Важная", map[string]any{"priority": "P2"})
		u.project("old", "Архивный")
		ro := u.task("old", "Только читать", map[string]any{"priority": "P3"})
		u.api("POST", "/api/projects/old/archive", map[string]any{"confirm": true}, nil)
		u.login()
		u.open("/browse/" + id(tk.ID))
		// Приоритет — строка панели полей (DOSKA-54), выбор сразу пишет.
		row := ".yt-fields .fr[data-field=priority]"
		if v := u.text(row + " .prio"); v != "P2" {
			u.Fatalf("приоритет в панели: %q", v)
		}
		u.click(row)
		u.wait("выбор приоритета", `document.querySelector(`+jsq(row+" .yt-pop .opt[data-value=P0]")+`)`)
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

// Вложения: два файла одним выбором, картинка с превью, файл скачивается,
// удаление по подтверждению.
func TestBrowserAttachmentUpload(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "С файлами", nil)
		dir := u.t.TempDir()
		png := filepath.Join(dir, "shot.png")
		// PNG 1×1, красная точка.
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
		var list struct{ Attachments []map[string]any }
		u.api("GET", "/api/tasks/"+id(tk.ID)+"/attachments", nil, &list)
		if len(list.Attachments) != 1 || list.Attachments[0]["name"] != "shot.png" {
			u.Errorf("вложения на сервере: %+v", list.Attachments)
		}
	})
}

// ---------- бэклог, поиск ----------

// Массовая правка: поля всем выбранным одним подтверждением, затем статус
// пакетом; выбор снимается.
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
		for _, x := range []*Task{t1, t2} {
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
		u.setValue("[data-bulk-select]", "status:in_progress")
		u.click("[data-bulk-apply]")
		u.waitToast("Changed: 2", false)
		for _, x := range []*Task{t1, t3} {
			if st := u.get(x.ID).Status; st != "in_progress" {
				u.Errorf("#%d после пакетной смены статуса: %q", x.ID, st)
			}
		}
	})
}

// Поиск: JQL находит, ошибка видна, запрос сохраняется фильтром; поиск в
// шапке фильтрует доску.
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

		u.fill(`form[data-filter-save] input[name=name]`, "Мои баги")
		u.nav(func() { u.click(`form[data-filter-save] button`) })
		u.wait("открыт сохранённый фильтр", `location.search.includes("filter=") && document.querySelector(".yt-ltools").textContent.includes("Мои баги")`)

		u.open("/search")
		u.fill("#jql", "project = = alpha")
		u.nav(func() { u.click("form.yt-qrow button.yt-btn.primary") })
		u.wait("ошибка запроса видна", `!!document.querySelector(".error[role=alert]") && document.querySelector(".error[role=alert]").textContent.trim() !== ""`)

		u.open("/?project=alpha")
		u.fill("header form.search input", "Ошибка")
		u.nav(func() { u.key("Enter") })
		u.wait("доска по запросу", `!!document.querySelector('`+cardSel(bug.ID)+`') && !document.querySelector('`+cardSel(other.ID)+`')`)
	})
}

// ---------- горячие клавиши ----------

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

// ? — подсказка, / — поиск, j/k — по задачам (и на русской раскладке),
// Enter — открыть, g+буква — переход (с проектом из адреса); в поле ввода
// клавиши — просто буквы.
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

// ---------- раскладка доски ----------

// 1440×900 (DOSKA-44, заменил прокрутку страницы из 627ae62): колонок больше,
// чем влезает, — доска прокручивается сама, вбок и вниз, а страница вбок не
// едет никогда; доска занимает остаток окна (её полоса — у нижнего края),
// заголовки колонок липнут к верху доски, автообновление не сбрасывает
// прокрутку. Колонки цветные — на доске проекта цветом статуса, на общей —
// цветом категории.
func TestBrowserBoardLayout1440(t *testing.T) {
	uiTest(t, func(u *U) {
		legacyStandardWorkflow(t, u.st) // колонка общей доски берёт цвет у первого процесса с таким ключом
		wf := u.workflow("Широкий", wideStatuses, nil)
		u.projectWithWorkflow("wide", "Широкий проект", wf)
		for _, st := range []string{"ready", "review", "verify", "done"} {
			u.task("wide", "Карточка "+st, map[string]any{"status": st})
		}
		for i := 1; i <= 20; i++ { // длинная колонка — доске есть куда листаться вниз
			u.task("wide", fmt.Sprintf("В работе %d", i), map[string]any{"status": "doing"})
		}
		u.login()
		u.viewport(1100, 900) // колонки теперь сжимаются до 112 px: чтобы доске было куда листаться, окно уже
		u.open("/?project=wide")
		var m struct {
			Cols, InnerW, InnerH, DocW, DocH, BoardScrollW, BoardClientW, BoardScrollH, BoardClientH int
			BoardBottom, BoardRight, LastRight, PageScrollX                                       float64
			HeadOffset                                                                             float64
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

		// Автообновление не сбрасывает прокрутку доски.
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
		for _, s := range wideStatuses { // DOSKA-31: общая доска — колонки по статусам, цвет статуса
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

// 390: доска листается сама колонками со снапом, страница вбок не едет;
// свайп переводит к следующей колонке.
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
		// Свайп справа налево по доске.
		var pt struct{ X, Y float64 }
		u.js(`(() => { const r = document.querySelector(".board .colh").getBoundingClientRect(); return {X: r.left + r.width * 0.8, Y: r.top + r.height / 2}; })()`, &pt)
		u.swipe(pt.X, pt.Y, -250)
		u.wait("доска пролистана", `document.querySelector(".board").scrollLeft > 0`)
		// Снап: после остановки колонка встаёт к краю доски (с учётом scroll-padding).
		u.wait("встала на колонку", `(() => { const b = document.querySelector(".board"); const edge = b.getBoundingClientRect().left + (parseFloat(getComputedStyle(b).scrollPaddingLeft) || 0);
  return [...b.querySelectorAll(".col")].some((c) => Math.abs(c.getBoundingClientRect().left - edge) < 3); })()`)
		if u.jsInt("scrollX") != 0 {
			u.Errorf("свайп по доске сдвинул страницу")
		}
	})
}

// DOSKA-46/53: «Add to sprint…» — один combobox: поиск по имени, группы Active
// и Planned, закрытых нет, стрелки/Enter/Esc, фокус обратно на кнопку;
// «→ Sprint N» одним щелчком; Undo; начатую из спринта не вынуть (400);
// у проекта без открытых спринтов кнопок нет.
func TestBrowserSprintPickerDOSKA46(t *testing.T) {
	uiTest(t, func(u *U) {
		f := doskaFlow()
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
		// DOSKA-31: спринт общий — у задачи другого проекта та же кнопка.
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
		// Пустой запрос: идущий, затем запланированные по дате начала; закрытого нет.
		if n := u.jsStr(`[...document.querySelectorAll(".combo [role=option] > span")].map((o) => o.textContent).join(",")`); n != "Sprint 4,Sprint 5,Sprint 6" {
			u.Errorf("варианты: %q", n)
		}
		u.key("Escape")
		u.wait("Esc: закрыт, фокус на кнопке", `!document.querySelector(".combo") && document.activeElement.matches(`+jsq(row+"[data-sprint-pick]")+`)`)

		// picker_by_name: «spr» → стрелка вниз → Sprint 5 → Enter.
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

		// Один щелчок — в идущий.
		u.click(row + ".quick-sprint")
		u.waitToast("→ Sprint 4", false)
		if got := u.get(tk.ID); got.SprintName != "Sprint 4" || got.Status != "ready" {
			u.Errorf("один щелчок: %s %s", got.SprintName, got.Status)
		}

		// Начатую не вынуть: сервер отказывает (400), а крестик на странице задачи отключён
		// (см. TestBrowserSprintRemoveStartedDOSKA58); задача на месте.
		if code, body := u.apiStatus("PATCH", "/api/tasks/"+id(wip.ID), map[string]any{"sprint": ""}); code != 400 || !strings.Contains(string(body), "move it to To Do first") {
			u.Errorf("снятие начатой: %d %s", code, body)
		}
		if got := u.get(wip.ID); got.SprintName != "Sprint 4" || got.Status != "in_progress" {
			u.Errorf("начатая после отказа: %s %s", got.SprintName, got.Status)
		}
	})
}

// Крестик «убрать из спринта» на странице задачи: у начатой (In Progress, Code Review,
// Testing) отключён с подсказкой «Move it to To Do first», у To Do работает.
func TestBrowserSprintRemoveStartedDOSKA58(t *testing.T) {
	uiTest(t, func(u *U) {
		f := doskaFlow()
		// To Do — очередь (как в боевых процессах), плюс Testing после Code Review.
		f.Statuses[1].Queue = true
		f.Statuses = append(f.Statuses, WStatus{Key: "qa", Label: "Testing", Category: "active"})
		f.Transitions = append(f.Transitions, Transition{"review", "qa"}, Transition{"qa", "done"})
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
			// Страница задачи (DOSKA-54): вместо крестика — пункт выбора спринта в панели;
			// у начатой его нет, вместо него подсказка.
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

// DOSKA-47: щелчок по карточке открывает /browse/KEY, а старая закладка /t/id
// приводит на тот же адрес.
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
