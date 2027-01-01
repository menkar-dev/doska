//go:build ui

package web

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
)

func init() {
	keyDefs["Ctrl+Alt+J"] = struct {
		key, code, text string
		vk, mod         int
	}{"j", "KeyJ", "", 74, 3}
	keyDefs["Ctrl+Alt+K"] = struct {
		key, code, text string
		vk, mod         int
	}{"k", "KeyK", "", 75, 3}
	keyDefs["Ctrl+Enter"] = struct {
		key, code, text string
		vk, mod         int
	}{"Enter", "Enter", "", 13, 2}
	keyDefs["Shift+Tab"] = struct {
		key, code, text string
		vk, mod         int
	}{"Tab", "Tab", "", 9, 8}
}

const cmdBox = `.yt-cmd`

func (u *U) cmdSeed() (ready, backlog *service.TaskDTO) {
	wf := u.ytWorkflow()
	u.projectWithWorkflow("cm", "Command", wf)
	ready = u.task("cm", "Ready one", map[string]any{"status": "ready", "estimate": 2})
	backlog = u.task("cm", "Backlog one", map[string]any{"estimate": 3})
	return
}

func (u *U) cmdPick(ids ...int64) {
	for _, id := range ids {
		u.click(fmt.Sprintf(`.yt-tbl input.pick[value="%d"]`, id))
	}
}

func (u *U) cmdState() string {
	return u.jsStr(`document.getElementById("cmd-root") ? document.getElementById("cmd-root").dataset.state : "closed"`)
}

func (u *U) cmdType(s string) {
	u.js(`(() => { const i = document.querySelector(".yt-cmd input"); i.focus(); i.select(); })()`, nil)
	u.key("Backspace")
	if err := u.p.call(u.ctx, "Input.insertText", map[string]any{"text": s}, nil); err != nil {
		u.Fatalf("ввод команды: %v", err)
	}
}

func TestBrowserCommandPreviewRefusal(t *testing.T) {
	uiTest(t, func(u *U) {
		ready, backlog := u.cmdSeed()
		sp := u.sprint("", "Sprint C", nil)
		u.startSprint(sp.ID)
		u.login()
		u.viewport(1440, 900)
		u.open("/search?jql=project+%3D+cm+ORDER+BY+title")
		u.wait("список", `document.querySelectorAll("table.yt-tbl tbody tr.yt-row").length === 2`)
		u.cmdPick(ready.ID, backlog.ID)
		u.key("Ctrl+Alt+J")
		u.wait("окно", `!!document.querySelector("`+cmdBox+`")`)
		if got := u.jsStr(`(() => { const b = document.querySelector("` + cmdBox + `"); return [b.getAttribute("role"), b.getAttribute("aria-modal"), !!document.getElementById(b.getAttribute("aria-labelledby"))].join(",") })()`); got != "dialog,true,true" {
			u.Errorf("роль окна: %s", got)
		}
		if !u.jsBool(`document.activeElement === document.querySelector("` + cmdBox + ` input")`) {
			u.Errorf("фокус не в поле команды")
		}
		if to := u.text(cmdBox + " header .to"); !strings.Contains(to, "2 issues") || !strings.Contains(to, ready.Handle()) || !strings.Contains(to, backlog.Handle()) {
			u.Errorf("цель окна: %q", to)
		}
		u.cmdType("state in progress")
		u.wait("отказ", `document.getElementById("cmd-root").dataset.state === "refused"`)
		rows := u.jsStr(`[...document.querySelectorAll("` + cmdBox + ` .prev li")].map((li) => li.querySelector(".ok, .no").textContent + " " + li.querySelector("a.tid").textContent).join("|")`)
		if want := "✗ " + backlog.Handle() + "|✓ " + ready.Handle(); rows != want {
			u.Errorf("строки предпросмотра: %q, ждали %q", rows, want)
		}
		if why := u.text(cmdBox + " .prev li .why"); why == "" {
			u.Errorf("у отказа нет причины сервера")
		}
		if !u.jsBool(`document.querySelector("` + cmdBox + ` footer .primary").disabled`) {
			u.Errorf("Apply активна при отказе")
		}
		u.key("Ctrl+Enter")
		time.Sleep(300 * time.Millisecond)
		if got := u.get(ready.ID); got.Status != "ready" {
			u.Errorf("пробный прогон записал: %s", got.Status)
		}
		// From Backlog only To Do is allowed.
		u.cmdType("sprint current state to do")
		u.wait("проходит", `document.getElementById("cmd-root").dataset.state === "ok"`)
		if u.jsBool(`document.querySelector("` + cmdBox + ` footer .primary").disabled`) {
			u.Errorf("Apply неактивна при чистом предпросмотре")
		}
		if got := u.get(backlog.ID); got.Status != "todo" || got.SprintName != "" {
			u.Errorf("пробный прогон записал: %s / %q", got.Status, got.SprintName)
		}
		u.cmdType("sprint current stat in progress")
		u.wait("ошибка разбора", `document.getElementById("cmd-root").dataset.state === "error"`)
		if txt := u.text(cmdBox + " .prev .note"); !strings.Contains(txt, "Position") {
			u.Errorf("ошибка разбора без позиции: %q", txt)
		}
		if !u.jsBool(`document.querySelector("` + cmdBox + ` footer .primary").disabled`) {
			u.Errorf("Apply активна при ошибке разбора")
		}
	})
}

func TestBrowserCommandApplyBulk(t *testing.T) {
	uiTest(t, func(u *U) {
		ready, other := u.cmdSeed()
		backlog := u.task("cm", "Second ready", map[string]any{"status": "ready", "estimate": 1})
		sp := u.sprint("", "Sprint C", nil)
		u.startSprint(sp.ID)
		u.login()
		u.viewport(1440, 900)
		u.open("/search?jql=project+%3D+cm+ORDER+BY+title")
		u.wait("список", `document.querySelectorAll("table.yt-tbl tbody tr.yt-row").length === 3`)
		u.cmdPick(ready.ID, backlog.ID)
		u.click(`.yt-selbar [data-command-open]`)
		u.wait("окно", `!!document.querySelector("`+cmdBox+`")`)
		u.cmdType("sprint current state in progress tag fresh")
		u.wait("метки нет", `document.getElementById("cmd-root").dataset.state === "error"`)
		if txt := u.text(cmdBox + " .prev .note"); !strings.Contains(txt, "fresh") || !strings.Contains(txt, "create label") {
			u.Errorf("объяснение про метку: %q", txt)
		}
		u.wait("пункт создания", `[...document.querySelectorAll("`+cmdBox+` [role=option]")].some((o) => o.textContent.includes("create label"))`)
		u.js(`[...document.querySelectorAll("`+cmdBox+` [role=option]")].find((o) => o.textContent.includes("create label")).click()`, nil)
		u.wait("прогон с меткой", `document.getElementById("cmd-root").dataset.state === "ok"`)
		if got := u.jsStr(`document.querySelector("` + cmdBox + ` footer .primary").textContent`); got != "Apply to 2" {
			u.Errorf("подпись Apply: %q", got)
		}
		if txt := u.text(cmdBox + " .prev ul"); !strings.Contains(txt, "In Progress") || !strings.Contains(txt, "+#fresh") {
			u.Errorf("изменения в предпросмотре: %q", txt)
		}
		u.click(cmdBox + ` textarea.cmt`)
		if err := u.p.call(u.ctx, "Input.insertText", map[string]any{"text": "bulk by command"}, nil); err != nil {
			u.Fatalf("комментарий: %v", err)
		}
		u.click(cmdBox + ` footer .primary`)
		u.wait("окно закрыто", `!document.querySelector("`+cmdBox+`")`)
		u.waitToast("Command applied to 2", false)
		for _, id := range []int64{ready.ID, backlog.ID} {
			got := u.get(id)
			if got.Status != "in_progress" || got.SprintName != "Sprint C" || len(got.Tags) != 1 || got.Tags[0] != "fresh" {
				u.Errorf("%s после команды: %s / %q / %v", got.Handle(), got.Status, got.SprintName, got.Tags)
			}
			var withLog struct{ Log []service.EntryDTO }
			u.api("GET", fmt.Sprintf("/api/tasks/%d", id), nil, &withLog)
			found := false
			for _, e := range withLog.Log {
				if e.Text == "bulk by command" {
					found = true
				}
			}
			if !found {
				u.Errorf("%s: комментарий команды не записан", got.Handle())
			}
		}
		if got := u.get(other.ID); got.Status != "todo" || got.SprintName != "" {
			u.Errorf("не выбранная задача тронута: %s / %q", got.Status, got.SprintName)
		}
		if n := u.jsInt(`document.querySelectorAll("#main input.pick:checked").length`); n != 0 {
			u.Errorf("выбор остался: %d", n)
		}
	})
}

func TestBrowserCommandSprintNext(t *testing.T) {
	uiTest(t, func(u *U) {
		_, backlog := u.cmdSeed()
		cur := u.sprint("", "Sprint Cur", nil)
		u.startSprint(cur.ID)
		u.sprint("", "Sprint Nxt", nil)
		u.login()
		u.viewport(1440, 900)
		u.open("/browse/" + backlog.Handle())
		u.key("Ctrl+Alt+J")
		u.wait("окно", `!!document.querySelector("`+cmdBox+`")`)
		if to := u.text(cmdBox + " header .to"); !strings.Contains(to, "1 issue") || !strings.Contains(to, backlog.Handle()) {
			u.Errorf("цель окна: %q", to)
		}
		u.cmdType("sprint next")
		u.wait("прогон", `document.getElementById("cmd-root").dataset.state === "ok"`)
		if txt := u.text(cmdBox + " .prev"); !strings.Contains(txt, "Sprint Nxt") || !strings.Contains(txt, "3 SP") {
			u.Errorf("итог по спринту в предпросмотре: %q", txt)
		}
		u.key("Ctrl+Enter")
		u.wait("окно закрыто", `!document.querySelector("`+cmdBox+`")`)
		if got := u.get(backlog.ID); got.SprintName != "Sprint Nxt" {
			u.Errorf("sprint next: %q", got.SprintName)
		}
		u.key("Ctrl+Alt+K")
		u.wait("окно с последней", `!!document.querySelector("`+cmdBox+` input") && document.querySelector("`+cmdBox+` input").value === "sprint next"`)
		u.wait("прогон последней", `document.getElementById("cmd-root").dataset.state === "ok"`)
		u.key("Escape")
		u.wait("закрыто", `!document.querySelector("`+cmdBox+`")`)
	})
}

func TestBrowserCommandApplyIsWhatPreviewShowed(t *testing.T) {
	uiTest(t, func(u *U) {
		ready, _ := u.cmdSeed()
		u.login()
		u.viewport(1440, 900)
		u.open("/search?jql=project+%3D+cm")
		u.wait("список", `document.querySelectorAll("table.yt-tbl tbody tr.yt-row").length === 2`)
		u.cmdPick(ready.ID)
		// Slowed dry runs open a window between typing and the answer.
		u.js(`(() => { window.__cmd = []; window.__slow = 0; const f = window.fetch; window.fetch = async (url, o) => {
  if (String(url) === "/api/v1/command") { const b = JSON.parse(o.body); window.__cmd.push(b); if (b.dry_run && window.__slow) await new Promise((r) => setTimeout(r, window.__slow)); }
  return f(url, o); }; })()`, nil)
		u.key("Ctrl+Alt+J")
		u.wait("окно", `!!document.querySelector("`+cmdBox+`")`)
		u.cmdType("priority P0")
		u.wait("прогон", `document.getElementById("cmd-root").dataset.state === "ok"`)
		primary := `document.querySelector("` + cmdBox + ` footer .primary")`
		if u.jsBool(primary + `.disabled`) {
			u.Fatalf("Apply неактивна при чистом предпросмотре")
		}
		u.key("Backspace")
		if !u.jsBool(primary + `.disabled`) {
			u.Errorf("Apply осталась активной, хотя строка изменилась")
		}
		u.key("Ctrl+Enter")
		// The run is still in flight, so it must not be applied.
		u.js(`window.__slow = 700`, nil)
		u.cmdType("priority P0")
		u.key("Ctrl+Enter")
		u.never("применение без свежего прогона", `window.__cmd.some((b) => !b.dry_run)`, 400*time.Millisecond)
		u.wait("свежий прогон", `document.getElementById("cmd-root").dataset.state === "ok" && !`+primary+`.disabled`)
		if got := u.get(ready.ID); got.Priority != 2 {
			u.Errorf("записано до Apply: приоритет %d", got.Priority)
		}
		u.click(cmdBox + ` footer .primary`)
		u.wait("применено", `window.__cmd.some((b) => !b.dry_run)`)
		if got := u.jsStr(`JSON.stringify(window.__cmd.filter((b) => !b.dry_run).map((b) => [b.command, b.ids.length, b.create_labels]))`); got != `[["priority P0",1,false]]` {
			u.Errorf("применённый запрос: %s", got)
		}
		u.wait("записано", `!document.querySelector("`+cmdBox+`")`)
		if got := u.get(ready.ID); got.Priority != 0 {
			u.Errorf("приоритет после Apply: %d", got.Priority)
		}
	})
}

func TestBrowserCommandDialogFocus(t *testing.T) {
	uiTest(t, func(u *U) {
		ready, _ := u.cmdSeed()
		u.login()
		u.viewport(1440, 900)
		u.open("/browse/" + ready.Handle())
		u.click(`header.top .cmd-top`)
		u.wait("окно", `!!document.querySelector("`+cmdBox+`")`)
		inside := `document.querySelector("` + cmdBox + `").contains(document.activeElement)`
		for i := 0; i < 7; i++ {
			u.key("Tab")
			if !u.jsBool(inside) {
				u.Fatalf("после Tab №%d фокус вне окна: %s", i+1, u.jsStr(`document.activeElement.outerHTML.slice(0, 80)`))
			}
		}
		u.key("Shift+Tab")
		if !u.jsBool(inside) {
			u.Errorf("после Shift+Tab фокус вне окна")
		}
		if !u.jsBool(`document.getElementById("main").hasAttribute("inert")`) {
			u.Errorf("страница под окном не inert")
		}
		// The first Esc closes the suggestions, the second the window.
		u.cmdType("sta")
		u.wait("подсказка", `!!document.querySelector("`+cmdBox+` [role=option]") && !document.querySelector("`+cmdBox+` .cmd-pop").hidden`)
		if u.jsStr(`document.querySelector("`+cmdBox+` input").getAttribute("aria-expanded")`) != "true" {
			u.Errorf("aria-expanded не true при открытом списке")
		}
		u.key("Escape")
		if !u.jsBool(`!!document.querySelector("` + cmdBox + `") && document.querySelector("` + cmdBox + ` .cmd-pop").hidden`) {
			u.Errorf("первый Esc должен закрыть только список")
		}
		u.key("Escape")
		u.wait("закрыто", `!document.querySelector("`+cmdBox+`")`)
		if !u.jsBool(`document.activeElement === document.querySelector("header.top .cmd-top")`) {
			u.Errorf("фокус не вернулся на вызвавшую кнопку: %s", u.jsStr(`document.activeElement.outerHTML.slice(0, 80)`))
		}
		if u.jsBool(`document.getElementById("main").hasAttribute("inert")`) {
			u.Errorf("inert остался после закрытия")
		}
		u.open("/search?jql=project+%3D+cm")
		u.key("Ctrl+Alt+J")
		u.waitToast("Select issues", true)
		if u.count(cmdBox) != 0 {
			u.Errorf("окно открылось без цели")
		}
	})
}

// The dry run returns tasks without decorate.
func TestBrowserCommandPreviewShowsOnlyNamedFields(t *testing.T) {
	uiTest(t, func(u *U) {
		ready, _ := u.cmdSeed()
		child := u.task("cm", "Child", map[string]any{"status": "ready", "parent": ready.Handle()})
		u.login()
		u.viewport(1440, 900)
		u.open("/search?jql=project+%3D+cm")
		u.wait("список", `document.querySelectorAll("table.yt-tbl tbody tr.yt-row").length === 3`)
		u.cmdPick(child.ID)
		u.js(`localStorage.setItem("tb.command.last", "priority P0")`, nil)
		u.key("Ctrl+Alt+J")
		u.wait("окно", `!!document.querySelector("`+cmdBox+`")`)
		u.key("Ctrl+Alt+K")
		u.wait("последняя команда внутри окна", `document.querySelector("`+cmdBox+` input").value === "priority P0"`)
		u.wait("прогон", `document.getElementById("cmd-root").dataset.state === "ok"`)
		txt := u.text(cmdBox + " .prev ul")
		if strings.Contains(txt, "Parent") || strings.Contains(txt, "State") || !strings.Contains(txt, "Priority") || !strings.Contains(txt, "P2") || !strings.Contains(txt, "P0") {
			u.Errorf("предпросмотр: %q", txt)
		}
	})
}

func TestBrowserCommandKeysDoNotReachPage(t *testing.T) {
	uiTest(t, func(u *U) {
		ready, _ := u.cmdSeed()
		u.login()
		u.viewport(1440, 900)
		u.open("/search?jql=project+%3D+cm+ORDER+BY+title")
		u.wait("список", `document.querySelectorAll("table.yt-tbl tbody tr.yt-row").length === 2`)
		u.cmdPick(ready.ID)
		u.key("Ctrl+Alt+J")
		u.wait("окно", `!!document.querySelector("`+cmdBox+`")`)
		u.click(cmdBox + ` header h2`)
		if !u.jsBool(`document.querySelector("` + cmdBox + `").contains(document.activeElement)`) {
			u.Errorf("фокус ушёл из окна после щелчка по заголовку")
		}
		u.js(`(() => { document.activeElement.blur(); document.body.focus(); })()`, nil) // focus goes to body, as after a click elsewhere
		u.key("j")
		u.key("x")
		u.key("Delete")
		if n := u.count(".kb-cur"); n != 0 {
			u.Errorf("j дошла до страницы под окном: %d", n)
		}
		if n := u.jsInt(`document.querySelectorAll("#main input.pick:checked").length`); n != 1 {
			u.Errorf("x/Delete дошли до страницы: выбрано %d", n)
		}
		u.key("Escape")
		u.wait("Esc закрыл окно", `!document.querySelector("`+cmdBox+`")`)
		if n := u.jsInt(`document.querySelectorAll("#main input.pick:checked").length`); n != 1 {
			u.Errorf("Esc снял выбор вместо закрытия окна: %d", n)
		}
	})
}
