//go:build ui

package app

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

var renamedStatuses = []workflow.WStatus{
	{Key: "ice", Label: "Icebox", Category: "backlog", Color: "#868e96"},
	{Key: "queued", Label: "Queued", Category: "active", Color: "#5c7080", Queue: true},
	{Key: "going", Label: "Going", Category: "active", Color: "#3b5bdb"},
	{Key: "review", Label: "Looking", Category: "active", Color: "#1098ad"},
	{Key: "waiting_owner", Label: "Parked", Category: "waiting", Color: "#b54708", WaitsOwner: true},
	{Key: "waiting_device", Label: "Shelved", Category: "waiting", Color: "#7048e8"},
	{Key: "shipped", Label: "Shipped", Category: "done", Color: "#2b8a3e"},
	{Key: "dropped", Label: "Dropped", Category: "cancelled", Color: "#adb5bd"},
}

var (
	defaultNamesEN = regexp.MustCompile(`\b(Backlog|To Do|In Progress|Code Review|Testing|Won't Do|Waiting for [Oo]wner|Waiting for [Dd]evice|Done)\b`)
	defaultNamesRU = regexp.MustCompile(`(?:^|[^\p{L}])(Бэклог|Backlog|К выполнению|В работе|Готово)(?:[^\p{L}]|$)`)
	dorDod         = regexp.MustCompile(`Definition of (Done|Ready)`)
)

// visibleText — текст внутри root вместе с подсказками и подписями, в том числе скрытыми панелями.
// Подсказка значка статуса (.pill) называет категорию, а не статус: категории — словарь движка (JQL category=…).
func (u *U) visibleText(root string) string {
	return u.jsStr(`(() => { const r = document.querySelector(` + jsq(root) + `), p = [r.innerText];
  r.querySelectorAll("[title],[aria-label],[placeholder]").forEach(e => p.push(e.classList.contains("pill") ? "" : e.title, e.getAttribute("aria-label"), e.getAttribute("placeholder")));
  r.querySelectorAll("option").forEach(o => p.push(o.textContent));
  return p.filter(Boolean).join("\n"); })()`)
}

// DOSKA-163: имена статусов — из процесса проекта; ни одного зашитого по умолчанию, в en и ru.
func TestBrowserStatusNamesFromWorkflowDOSKA163(t *testing.T) {
	// Название места «общий бэклог» подменяем: любое «Backlog»/«Бэклог» на странице — зашитое.
	renamePlace(t, map[string]string{"": "Stockpile", "mid": "Stockpile", "gen": "Stockpile", "acc": "Stockpile", "prep": "Stockpile"}, map[string]string{"": "Резерв", "mid": "резерв", "gen": "резерва", "acc": "резерв", "prep": "резерве"})
	uiTest(t, func(u *U) {
		wf := u.workflow("Renamed", renamedStatuses, nil)
		u.projectWithWorkflow("ren", "Ren", wf)
		cur := u.sprint("ren", "Sprint 9", nil)
		u.startSprint(cur.ID)
		inSprint := u.task("ren", "Alpha card", map[string]any{"sprint": cur.ID})
		started := u.task("ren", "Beta card", map[string]any{"sprint": cur.ID, "status": "going"})
		finished := u.task("ren", "Gamma card", map[string]any{"sprint": cur.ID, "status": "going"})
		u.patch(finished.ID, map[string]any{"status": "shipped"})
		viaTask := u.task("ren", "Delta card", map[string]any{"sprint": cur.ID})
		u.task("ren", "Epsilon card", nil)
		lit := u.task("ren", "Lit {sn:backlog}", map[string]any{"description": "Body {sn:queue}"})
		u.login()
		u.viewport(1440, 900)

		// Пользовательский текст с токеном — как есть: редактор берёт исходник со страницы, Save его не портит.
		u.open("/t/" + id(lit.ID))
		u.key("e")
		u.wait("заголовок в правке", `document.activeElement && document.activeElement.matches("h1 [data-inline-input=title]")`)
		if v := u.jsStr(`document.activeElement.value`); v != "Lit {sn:backlog}" {
			u.Errorf("заголовок в редакторе: %q", v)
		}
		u.key("Tab")
		u.wait("описание в правке", `document.activeElement && document.activeElement.matches("textarea[data-inline-input=description]")`)
		if v := u.jsStr(`document.activeElement.value`); v != "Body {sn:queue}" {
			u.Errorf("описание в редакторе: %q", v)
		}
		u.js(`(() => { const t = document.activeElement; t.setSelectionRange(t.value.length, t.value.length); })()`, nil)
		u.typeText(" +")
		u.ctrlEnter()
		u.waitToast("Description saved", false)
		if got := u.get(lit.ID); got.Description != "Body {sn:queue} +" || got.Title != "Lit {sn:backlog}" {
			u.Errorf("после Save: %q / %q", got.Title, got.Description)
		}

		pages := []struct {
			path string
			want []string
		}{
			{"/?project=ren&sprint=", []string{"Icebox", "Queued", "Going"}},
			{"/backlog?project=ren", []string{"Icebox"}},
			{"/sprints/plan?project=ren", []string{"Icebox", "Queued", "Shipped"}},
			{"/dashboard?project=ren", []string{"Icebox", "Queued", "Going"}},
			{"/sprints?project=ren", []string{"Icebox"}},
			{"/status?project=ren", []string{"Going"}},
			{"/reports?project=ren", []string{"Queued"}},
			{"/t/" + id(started.ID), []string{"Queued"}},
			{"/t/" + id(inSprint.ID), []string{"Icebox"}},
		}
		shotDir := os.Getenv("DOSKA163_SHOTS")
		for _, lang := range []string{"en", "ru"} {
			ban := defaultNamesEN
			if lang == "ru" {
				ban = defaultNamesRU
				u.open("/")
				u.nav(func() { u.click("form.lang button") })
			}
			for _, p := range pages {
				u.open(p.path)
				txt := dorDod.ReplaceAllString(u.visibleText("body"), "")
				if m := ban.FindStringSubmatch(txt); m != nil {
					i := strings.Index(txt, m[0])
					u.Errorf("%s %s: зашитое имя %q: …%s…", lang, p.path, m[0], strings.ReplaceAll(txt[max(0, i-100):min(len(txt), i+100)], "\n", " | "))
				}
				for _, w := range p.want {
					if !strings.Contains(txt, w) {
						u.Errorf("%s %s: нет имени %q из процесса", lang, p.path, w)
					}
				}
				if shotDir != "" && lang == "en" && strings.HasPrefix(p.path, "/") && !strings.HasPrefix(p.path, "/t/") &&
					!strings.HasPrefix(p.path, "/dash") && !strings.HasPrefix(p.path, "/status") && !strings.HasPrefix(p.path, "/rep") {
					name := strings.NewReplacer("/", "_", "?", "_", "=", "_", "&", "_").Replace(p.path)
					u.shot(shotDir+"/"+name+".png", 1440)
					u.viewport(1440, 900)
				}
			}
			// Настройки: блок «показывать на доске» зовёт бэклог именем из процесса проекта.
			u.open("/settings/projects/ren")
			if b := u.text("[data-board-settings] .board-opt"); !strings.Contains(strings.ToLower(b), strings.ToLower(i18n.Tr(lang, "place.backlog"))) || ban.MatchString(b) {
				u.Errorf("%s: настройки доски: %q", lang, b)
			}
			// Палитра команд: пример команды.
			u.open("/search?project=ren&jql=project+%3D+ren+ORDER+BY+title")
			u.wait("список", `document.querySelectorAll("table.yt-tbl tbody tr.yt-row").length > 0`)
			u.cmdPick(started.ID)
			u.key("Ctrl+Alt+J")
			u.wait("палитра", `!!document.querySelector(".yt-cmd input")`)
			if txt := u.visibleText(".yt-cmd"); ban.MatchString(txt) || !strings.Contains(txt, "Going") && lang == "en" {
				u.Errorf("%s: палитра: %q", lang, ban.FindString(txt))
			}
			u.key("Escape")
		}

		// Тосты: возврат из спринта на планировании и со страницы задачи.
		u.nav(func() { u.click("form.lang button") }) // обратно на en
		u.open("/sprints/plan?project=ren")
		u.click(u.planRow(inSprint.ID) + " button[data-plan-remove]")
		u.waitToast("is back in Stockpile", false)
		if tt := u.toast(); defaultNamesEN.MatchString(tt) {
			u.Errorf("тост плана: %q", tt)
		}
		u.open("/t/" + id(viaTask.ID))
		u.js(`(() => { const b = document.createElement("button"); b.dataset.sprintRemove = "1"; b.textContent = "x";
  document.querySelector(".sprint-pick").append(b); b.click(); })()`, nil)
		u.waitToast("back in Stockpile", false)
		if tt := u.toast(); defaultNamesEN.MatchString(tt) {
			u.Errorf("тост задачи: %q", tt)
		}
	})
}
