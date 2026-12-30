//go:build ui

package web

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

const issueDlg = `document.querySelector("#dlg-issue")`

// newForm открывает диалог щелчком по sel и отдаёт, чем он заполнен.
func (u *U) newForm(sel string) map[string]string {
	u.clickUntil(sel, "диалог", issueDlg+`.open`)
	return u.formState()
}

func (u *U) formState() map[string]string {
	var m map[string]string
	u.js(`(() => { const d = `+issueDlg+`, e = d.querySelector("form").elements, m = {};
  for (const k of ["project", "type", "assignee", "status", "sprint", "parent", "link_type"]) m[k] = e[k].value;
  const s = e.sprint.selectedOptions[0]; m.sprint_id = s.dataset.id || "";
  m.reporter = d.querySelector("[data-create-reporter]").textContent.trim();
  m.link = d.querySelector(".f-link").hidden ? "" : d.querySelector("[data-create-link-to]").textContent;
  return m; })()`, &m)
	return m
}

func (u *U) submitNew(title string) *service.TaskDTO {
	u.fill("#dlg-issue input[name=title]", title)
	u.key("Enter")
	u.wait("диалог закрыт", `!`+issueDlg+`.open`)
	return u.byTitle(title)
}

func (u *U) byTitle(title string) *service.TaskDTO {
	var list struct {
		Tasks []service.TaskDTO `json:"items"`
	}
	u.api("GET", "/api/tasks?limit=500", nil, &list)
	for i := range list.Tasks {
		if list.Tasks[i].Title == title {
			return u.get(list.Tasks[i].ID)
		}
	}
	u.Fatalf("задача %q не создана", title)
	return nil
}

// Из бэклога: автор виден в форме и записан, исполнитель пуст, пока не выбран; «взять себе» назначает вошедшего.
func TestBrowserCreateFromBacklogPeople(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		if _, err := u.st.CreateUser(context.Background(), store.UserInput{Username: "alice", Password: "alice-password-1", Role: "admin"}); err != nil {
			u.Fatalf("%v", err)
		}
		u.task("alpha", "Known assignee", map[string]any{"assignee": "bot-docs"})
		check := func(who string) {
			u.open("/backlog?project=alpha")
			f := u.newForm("#main [data-new=issue]:not([data-parent])")
			if !strings.HasSuffix(strings.ToLower(f["reporter"]), who) || f["assignee"] != "" {
				u.Fatalf("%s: в форме автор %q, исполнитель %q", who, f["reporter"], f["assignee"])
			}
			if n := u.count(`#assignees option[value="bot-docs"]`); n != 1 {
				u.Errorf("подсказка исполнителя: %d", n)
			}
			plain := u.submitNew("Plain by " + who)
			u.wait("строка на месте", `!!document.querySelector('li.row.just-created[data-id="`+id(plain.ID)+`"]')`)
			if !strings.HasPrefix(strings.TrimPrefix(u.url(), u.base), "/backlog") || plain.Assignee != "" {
				u.Errorf("%s: адрес %s, исполнитель %q", who, u.url(), plain.Assignee)
			}
			u.newForm("#main [data-new=issue]:not([data-parent])")
			u.click("#dlg-issue [data-create-me]")
			mine := u.submitNew("Mine by " + who)
			u.open("/browse/" + mine.Handle())
			for _, field := range []string{"reporter", "assignee"} {
				if v := u.text(`.yt-fields .fr[data-field=` + field + `] .v`); !strings.HasSuffix(strings.ToLower(strings.TrimSpace(v)), who) {
					u.Errorf("%s: %s на странице задачи %q", who, field, v)
				}
			}
		}
		u.login()
		check(store.Owner())
		u.logout()
		u.loginUser("alice", "alice-password-1")
		check("alice")
	})
}

// Каждое место открывает один диалог со своим контекстом, и задача создаётся там, откуда её завели.
func TestBrowserCreatePlaces(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 10)
		later := u.sprint("alpha", "Sprint 6", map[string]any{"start_date": "2027-01-10"})
		epic := u.task("alpha", "Big thing", map[string]any{"type": "epic"})
		u.task("alpha", "In the epic", map[string]any{"parent": epic.ID, "sprint": w.cur.ID})
		u.login()
		for _, c := range []struct {
			name, path, sel string
			form            map[string]string // чем заполнена форма
			status          string
			sprint          int64
			parent          int64
		}{
			{"шапка", "/activity", "header.top [data-new=issue]", map[string]string{"project": "", "sprint": ""}, "backlog", 0, 0},
			{"доска", "/?project=alpha", ".yt-tools [data-new=issue]", map[string]string{"project": "alpha", "sprint": ""}, "backlog", 0, 0},
			{"колонка To Do", "/?project=alpha", `[data-new=issue][data-status=ready]`, map[string]string{"sprint": "current", "status": "ready"}, "ready", w.cur.ID, 0},
			{"колонка In Progress", "/?project=alpha", `[data-new=issue][data-status=in_progress]`, map[string]string{"sprint": "current", "status": "in_progress"}, "in_progress", w.cur.ID, 0},
			{"бэклог доски", "/?project=alpha", `[data-backlog-panel] [data-new=issue]`, map[string]string{"sprint": ""}, "backlog", 0, 0},
			{"дорожка эпика", "/?project=alpha&lanes=epic", fmt.Sprintf(`.yt-lane[data-lane=e%d] [data-add-card]`, epic.ID),
				map[string]string{"parent": id(epic.ID), "sprint": "current", "type": "task"}, "ready", w.cur.ID, epic.ID},
			{"бэклог", "/backlog?project=alpha", "header.top [data-new=issue]", map[string]string{"project": "alpha", "sprint": ""}, "backlog", 0, 0},
			{"идущий спринт", "/sprints?project=alpha", fmt.Sprintf(`[data-new=issue][data-in-sprint="%d"]`, w.cur.ID), map[string]string{"project": "alpha", "sprint": "current"}, "ready", w.cur.ID, 0},
			{"следующий спринт", "/sprints", fmt.Sprintf(`[data-new=issue][data-in-sprint="%d"]`, w.next.ID), map[string]string{"sprint": "next"}, "ready", w.next.ID, 0},
			{"дальний спринт", "/sprints", fmt.Sprintf(`[data-new=issue][data-in-sprint="%d"]`, later.ID), map[string]string{"sprint": id(later.ID)}, "ready", later.ID, 0},
			{"эпик", "/browse/" + epic.Handle(), ".yt-add-btn[data-new=issue]", map[string]string{"parent": id(epic.ID), "type": "task", "project": "alpha"}, "backlog", 0, epic.ID},
			{"подзадача", "/browse/" + w.b1.Handle(), ".yt-add-btn[data-new=issue]", map[string]string{"parent": id(w.b1.ID), "type": "subtask"}, "backlog", 0, w.b1.ID},
			{"дорожная карта", "/roadmap?project=beta", "#main [data-new=issue]", map[string]string{"type": "epic", "project": "beta"}, "backlog", 0, 0},
			// no project on the page: the one the last card went to
			{"импорт из CSV", "/settings/import", "header.top [data-new=issue]", map[string]string{"project": "beta", "sprint": ""}, "backlog", 0, 0},
		} {
			u.open(c.path)
			got := u.newForm(c.sel)
			for k, v := range c.form {
				if got[k] != v {
					u.Errorf("%s: %s = %q, ждали %q", c.name, k, got[k], v)
				}
			}
			if !strings.HasSuffix(strings.ToLower(got["reporter"]), store.Owner()) {
				u.Errorf("%s: автор %q", c.name, got["reporter"])
			}
			if n := u.count("#dlg-issue .modal-form [hidden]:not(.f-link):not([data-create-parent-clear]):not(.form-err):not([type=hidden]):not(.f-parent)"); n != 0 {
				u.Errorf("%s: скрыто полей %d", c.name, n)
			}
			if got["project"] == "" { // без проекта — другой процесс; в проекте выбранный статус остаётся
				u.setValue("#dlg-issue select[name=project]", "alpha")
			}
			tk := u.submitNew("From " + c.name)
			var sprint, parent int64
			if tk.SprintID != nil {
				sprint = *tk.SprintID
			}
			if d, err := u.st.Detail(context.Background(), tk.ID); err == nil && d.Relations.Parent != nil {
				parent = d.Relations.Parent.ID
			}
			if tk.Status != c.status || sprint != c.sprint || parent != c.parent {
				u.Errorf("%s: статус %s, спринт %d, родитель %d; ждали %s, %d, %d", c.name, tk.Status, sprint, parent, c.status, c.sprint, c.parent)
			}
			if strings.HasPrefix(c.name, "колонка") {
				u.wait(c.name+": карточка в колонке", u.inCol(tk.ID, c.status))
			}
		}
	})
}

// «Следующий спринт», когда он не заведён: задача остаётся в бэклоге с отметкой, тост называет место.
func TestBrowserCreateNextSprintMark(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		u.login()
		u.open("/backlog?project=alpha")
		u.newForm("#main [data-new=issue]")
		u.setValue("#dlg-issue select[name=sprint]", "next")
		tk := u.submitNew("Later")
		u.waitToast("Next sprint", false)
		if tk.SprintID != nil || !tk.NextSprint {
			u.Errorf("спринт %v, отметка %v", tk.SprintID, tk.NextSprint)
		}
		u.wait("группа", `!!document.querySelector('[data-next-group] li[data-id="`+id(tk.ID)+`"]')`)
		if f := u.newForm("[data-next-group] [data-new=issue]"); f["sprint"] != "next" {
			u.Errorf("из группы: %q", f["sprint"])
		}
	})
}

// Из выбора связи: набранное становится заголовком, связь видна в форме и ставится после создания.
func TestBrowserCreateLinked(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		a := u.task("alpha", "Source", nil)
		u.login()
		u.open("/browse/" + a.Handle())
		u.click("[data-unfold=link]")
		u.setValue("form[data-form=link] select[name=type]", "blocks")
		u.click("[data-link-pick]")
		u.wait("комбобокс", `document.activeElement.matches(".combo input")`)
		u.fill(".combo input", "Brand new")
		u.key("Enter") // до ответа поиска Enter ничего не заводит
		if u.jsBool(issueDlg + `.open`) {
			u.Fatalf("диалог открылся без выбора")
		}
		u.wait("нет совпадений", `!!document.querySelector(".combo .combo-empty")`)
		u.click(".combo .combo-new")
		u.wait("диалог", issueDlg+`.open`)
		f := u.formState()
		if f["link_type"] != "blocked_by" || !strings.Contains(f["link"], a.Handle()+" Source") || f["project"] != "alpha" {
			u.Errorf("форма: %v", f)
		}
		if v := u.jsStr(issueDlg + `.querySelector("input[name=title]").value`); v != "Brand new" {
			u.Errorf("заголовок %q", v)
		}
		u.key("Enter")
		u.waitToast("Created", false)
		d, _ := u.st.Detail(context.Background(), a.ID)
		if len(d.Relations.Blocks) != 1 || d.Relations.Blocks[0].Title != "Brand new" {
			u.Errorf("связи: %+v", d.Relations.Blocks)
		}
		u.wait("связь на странице", `document.querySelector(".yt-links").textContent.includes("Brand new")`)
		u.never("выбор задачи открылся сам", `!!document.querySelector(".combo")`, 400*1e6)
	})
}

// Родитель меняется в форме; Esc в выборе закрывает только выбор; эпику родитель не положен.
func TestBrowserCreateParentPick(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		epic := u.task("alpha", "Big thing", map[string]any{"type": "epic"})
		task := u.task("alpha", "Plain parent", nil)
		u.login()
		u.open("/browse/" + task.Handle())
		u.newForm(".yt-add-btn[data-new=issue]")
		u.click("[data-create-parent]")
		u.wait("комбобокс", `document.activeElement.matches("dialog .combo input")`)
		u.key("Escape")
		u.wait("закрыт выбор", `!document.querySelector(".combo")`)
		if !u.jsBool(issueDlg+`.open`) || !u.jsBool(`document.activeElement.matches("[data-create-parent]")`) {
			u.Fatalf("Esc в выборе закрыл диалог или потерял фокус")
		}
		u.setValue("#dlg-issue select[name=type]", "task")
		u.click("[data-create-parent]")
		u.wait("эпик предложен", `document.querySelector(".combo [role=option]")?.textContent.includes("Big thing")`)
		u.key("Enter")
		if f := u.formState(); f["parent"] != id(epic.ID) || f["type"] != "task" || !u.jsBool(issueDlg+`.querySelector("option[value=subtask]").disabled`) {
			u.Errorf("после выбора эпика: %v", f)
		}
		u.click("[data-create-parent-clear]")
		u.setValue("#dlg-issue select[name=type]", "epic")
		if !u.jsBool(issueDlg + `.querySelector(".f-parent").hidden`) {
			u.Errorf("у эпика предлагается родитель")
		}
		if tk := u.submitNew("Another epic"); tk.Type != "epic" {
			u.Errorf("тип %s", tk.Type)
		}
	})
}

// failFetch — следующий запрос method к API получает отказ сервера.
func (u *U) failFetch(method string) {
	u.js(`(() => { const real = window.fetch; window.fetch = (url, o) => {
  if (!o || o.method !== `+jsq(method)+`) return real(url, o);
  window.fetch = real;
  return Promise.resolve(new Response(JSON.stringify({error: "no luck"}), {status: 400, headers: {"Content-Type": "application/json"}}));
}; })()`, nil)
}

// Отказ создания оставляет набранное; отказ перевода после создания не заводит вторую задачу, а назван в тосте.
func TestBrowserCreateFailures(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 10)
		u.login()
		u.open("/?project=alpha")
		u.newForm(`[data-new=issue][data-status=in_progress]`)
		u.fill("#dlg-issue textarea[name=description]", "Long story")
		u.fill("#dlg-issue input[name=assignee]", "bot-docs")
		u.fill("#dlg-issue input[name=title]", "Stubborn")
		u.failFetch("POST")
		u.key("Enter")
		u.wait("ошибка в диалоге", `!`+issueDlg+`.querySelector("[data-dialog-err]").hidden`)
		f := u.formState()
		if f["assignee"] != "bot-docs" || f["status"] != "in_progress" || f["sprint"] != "current" ||
			!u.jsBool(issueDlg+`.querySelector("[name=description]").value === "Long story"`) {
			u.Errorf("после отказа форма: %v", f)
		}
		u.failFetch("PATCH")
		tk := u.submitNew("Stubborn")
		u.waitToast("Not moved to In Progress: no luck", true)
		if tk.Status != "ready" || tk.SprintID == nil || *tk.SprintID != w.cur.ID || tk.Assignee != "bot-docs" {
			u.Errorf("создана: %+v", tk)
		}
	})
}

// Клавиша n открывает диалог на любой странице; фокус возвращается туда, откуда его открыли, и после создания.
func TestBrowserCreateKeyboard(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 10)
		u.login()
		for _, path := range []string{"/", "/backlog", "/sprints", "/roadmap?project=alpha", "/releases", "/browse/" + w.b1.Handle()} {
			u.open(path)
			u.key("n")
			u.wait(path+": диалог", issueDlg+`.open`)
			u.key("Escape")
			u.wait(path+": закрыт", `!`+issueDlg+`.open`)
		}
		u.open("/?project=alpha")
		plus := `[data-new=issue][data-status=ready]`
		u.newForm(plus)
		u.key("Escape")
		u.wait("фокус после отмены", `document.activeElement.matches(`+jsq(plus)+`)`)
		u.newForm(plus)
		u.submitNew("Focus test")
		u.waitToast("Created", false)
		u.wait("фокус после создания", `document.activeElement.matches(`+jsq(plus)+`)`)
	})
}

// Повторная n при открытом диалоге: набранное цело, задача создаётся одна.
func TestBrowserCreateKeyTwice(t *testing.T) {
	uiTest(t, func(u *U) {
		planSetup(u, false, 10)
		u.login()
		u.open("/?project=alpha")
		u.key("n")
		u.wait("диалог", issueDlg+`.open`)
		u.fill("#dlg-issue input[name=title]", "Typed once")
		var on, title string
		u.js(`(document.activeElement.blur(), document.activeElement.tagName)`, &on)
		u.key("n")
		u.js(issueDlg+`.querySelector("input[name=title]").value`, &title)
		if title != "Typed once" {
			u.Fatalf("после второй n (фокус на %s) заголовок %q", on, title)
		}
		u.js(`(window.TB.creators.issue(null), `+issueDlg+`.querySelector("input[name=title]").value)`, &title)
		if title != "Typed once" {
			u.Fatalf("после второго вызова заголовок %q", title)
		}
		u.submitNew("Typed once")
		var list struct {
			Tasks []service.TaskDTO `json:"items"`
		}
		u.api("GET", "/api/tasks?limit=500", nil, &list)
		n := 0
		for _, x := range list.Tasks {
			if x.Title == "Typed once" {
				n++
			}
		}
		if n != 1 {
			u.Errorf("создано задач: %d", n)
		}
	})
}

// Телефон: форма в ширину экрана, кнопки видны; снимки — в UI_SHOTS.
func TestBrowserCreatePhone(t *testing.T) {
	uiTest(t, func(u *U) {
		w := planSetup(u, false, 10)
		u.task("alpha", "Big thing", map[string]any{"type": "epic"})
		u.login()
		dir := os.Getenv("UI_SHOTS")
		snap := func(name string, width, height int) {
			if dir == "" {
				return
			}
			os.MkdirAll(dir, 0o755)
			u.capture(filepath.Join(dir, name+".png"), width, height)
		}
		for _, lang := range []string{"en", "ru"} {
			u.lang(lang)
			u.viewport(390, 844)
			u.open("/backlog?project=alpha")
			snap("phone-page-"+lang, 390, 844)
			u.newForm("#main [data-new=issue]")
			if over := u.jsInt(`(() => { const d = ` + issueDlg + `; return Math.max(d.scrollWidth - d.clientWidth, document.documentElement.scrollWidth - innerWidth); })()`); over > 0 {
				u.Errorf("%s: лишняя ширина %d", lang, over)
			}
			if !u.jsBool(`(() => { const r = ` + issueDlg + `.querySelector("button.primary").getBoundingClientRect(); return r.bottom <= innerHeight && r.height >= 32; })()`) {
				u.Errorf("%s: кнопка «Создать» не на экране", lang)
			}
			snap("phone-top-"+lang, 390, 844)
			u.js(issueDlg+`.scrollTo(0, 420)`, nil)
			snap("phone-fields-"+lang, 390, 844)
			u.viewport(1280, 900)
			for _, dark := range []bool{false, true} {
				u.dark(dark)
				theme := map[bool]string{false: "light", true: "dark"}[dark]
				u.open("/backlog?project=alpha")
				u.newForm("#main [data-new=issue]")
				snap("backlog-"+lang+"-"+theme, 1280, 900)
				u.open("/?project=alpha")
				snap("board-"+lang+"-"+theme, 1280, 900)
				u.newForm(`[data-new=issue][data-status=in_progress]`)
				snap("column-"+lang+"-"+theme, 1280, 900)
				u.open("/sprints?project=alpha")
				snap("sprints-"+lang+"-"+theme, 1280, 900)
				u.open("/browse/" + w.b1.Handle())
				u.newForm(`.yt-add-btn[data-new=issue]`)
				u.click("[data-create-parent]")
				u.wait("выбор", `!!document.querySelector(".combo [role=option], .combo .combo-empty")`)
				snap("subtask-"+lang+"-"+theme, 1280, 900)
			}
			u.dark(false)
		}
	})
}

// capture — снимок видимой части окна: диалог и липкая шапка остаются там, где их видит человек.
func (u *U) capture(file string, w, h int) {
	u.viewport(w, h)
	var out struct {
		Data []byte `json:"data"`
	}
	if err := u.p.call(u.ctx, "Page.captureScreenshot", map[string]any{"format": "png"}, &out); err != nil {
		u.Fatalf("снимок: %v", err)
	}
	if err := os.WriteFile(file, out.Data, 0o644); err != nil {
		u.Fatalf("снимок: %v", err)
	}
}
