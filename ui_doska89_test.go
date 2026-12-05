//go:build ui

package main

// DOSKA-155: UI чеклистов DoR/DoD — блоки на карточке, значки, настройки проекта, диалог warn.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func clItems(texts ...string) []ChecklistItem {
	out := make([]ChecklistItem, len(texts))
	for i, tx := range texts {
		out[i] = ChecklistItem{ID: fmt.Sprintf("i%d", i+1), Text: tx, Required: i < 2}
	}
	return out
}

// clProject — проект с процессом доски; списки задаются, незаданный остаётся выключенным.
func clProject(u *U, key string, dor, dod *ChecklistCfg) {
	wf := u.workflow("DoRDoD "+key, laneStatuses, nil)
	u.projectWithWorkflow(key, strings.ToUpper(key), wf)
	clSet(u, key, dor, dod)
}

func clSet(u *U, key string, dor, dod *ChecklistCfg) {
	body := map[string]any{}
	if dor != nil {
		body["cf_dor"] = dor
	}
	if dod != nil {
		body["cf_dod"] = dod
	}
	if len(body) > 0 {
		u.api("PUT", "/api/projects/"+key+"/checklists", body, nil)
	}
}

func clOn(mode string, texts ...string) *ChecklistCfg {
	return &ChecklistCfg{Enabled: true, Mode: mode, Items: clItems(texts...)}
}

func (u *U) openIssue(id int64) {
	u.open(fmt.Sprintf("/browse/%d", id))
	u.wait("панель полей", `!!document.querySelector(".yt-fields .fr[data-field=status]")`)
}

// ackDialog ждёт диалог warn и возвращает его текст.
func (u *U) ackDialog() string {
	u.wait("диалог DoR/DoD", `!!document.querySelector("#ack-dialog")`)
	return u.text("#ack-dialog")
}

func (u *U) noDialog(desc string) {
	u.never(desc+": диалог не должен открываться", `!!document.querySelector("#ack-dialog")`, 600*1e6)
}

// Оба списка выключены: ни блоков, ни значков, переходы без диалога, настройки показывают выключенные.
func TestBrowserChecklistsOffDOSKA155(t *testing.T) {
	uiTest(t, func(u *U) {
		clProject(u, "off", nil, nil)
		a := u.task("off", "Plain card", map[string]any{"estimate": 2, "status": "ready"})
		u.login()
		u.openIssue(a.ID)
		if n := u.count(".yt-cl"); n != 0 {
			u.Errorf("блоков чеклистов на карточке: %d", n)
		}
		u.open("/?project=off&sprint=")
		u.wait("доска", fmt.Sprintf(`!!document.querySelector(%s)`, jsq(cardSel(a.ID))))
		if n := u.count(".cl-badge"); n != 0 {
			u.Errorf("значков на доске: %d", n)
		}
		u.open("/search?jql=project%20%3D%20off")
		u.wait("список", `document.querySelectorAll("tr.yt-row").length > 0`)
		if n := u.count(".cl-badge"); n != 0 {
			u.Errorf("значков в списке: %d", n)
		}
		u.open("/settings?cl=off")
		u.wait("настройки", `document.querySelectorAll("[data-cl-editors] fieldset").length === 2`)
		if n := u.jsInt(`document.querySelectorAll("[data-cl-editors] [data-cl-on]:checked").length`); n != 0 {
			u.Errorf("включённых переключателей: %d", n)
		}
		u.open("/?project=off&sprint=")
		u.wait("доска", fmt.Sprintf(`!!document.querySelector(%s)`, jsq(cardSel(a.ID))))
		u.setValue(fmt.Sprintf(`select[data-status-of="%d"]`, a.ID), "done")
		u.wait("перешла", u.inCol(a.ID, "done"))
		b := u.task("off", "Leaves backlog", nil)
		u.openIssue(b.ID)
		u.js(`void TBIssue.patch({status: "ready"}, "ok", "status")`, nil)
		u.wait("вышла из Backlog", `document.querySelector(".yt-fields .fr[data-field=status] .pill").textContent.trim() === "To Do"`)
		u.noDialog("выключенные списки")
	})
}

// Включён только DoD: блок Done и значок DoD есть, выход из Backlog без диалога.
func TestBrowserChecklistsOnlyDoDDOSKA155(t *testing.T) {
	uiTest(t, func(u *U) {
		clProject(u, "dod", nil, clOn("warn", "Tests green", "Docs", "Extra"))
		a := u.task("dod", "Card", map[string]any{"status": "ready"})
		b := u.task("dod", "Leaves backlog", nil)
		u.login()
		u.openIssue(a.ID)
		if u.count(`.yt-cl[data-checklist=cf_dod]`) != 1 || u.count(`.yt-cl[data-checklist=cf_dor]`) != 0 {
			u.Errorf("блоки: dod=%d dor=%d", u.count(`.yt-cl[data-checklist=cf_dod]`), u.count(`.yt-cl[data-checklist=cf_dor]`))
		}
		u.open("/?project=dod&sprint=")
		u.wait("доска", fmt.Sprintf(`!!document.querySelector(%s)`, jsq(cardSel(a.ID))))
		if u.count(`.cl-badge[data-cl-badge=cf_dod]`) != 1 || u.count(`.cl-badge[data-cl-badge=cf_dor]`) != 0 {
			u.Errorf("значки неверные")
		}
		if got := u.text(`.cl-badge[data-cl-badge=cf_dod]`); got != "DoD 0/3" {
			u.Errorf("значок: %q", got)
		}
		u.openIssue(b.ID)
		u.js(`void TBIssue.patch({status: "ready"}, "ok", "status")`, nil)
		u.wait("вышла из Backlog без диалога", `document.querySelector(".yt-fields .fr[data-field=status] .pill").textContent.trim() === "To Do"`)
		u.noDialog("только DoD")
	})
}

// Включён только DoR: зеркало — блок Ready, значок DoR, закрытие без диалога.
func TestBrowserChecklistsOnlyDoRDOSKA155(t *testing.T) {
	uiTest(t, func(u *U) {
		clProject(u, "dor", nil, nil)
		a := u.task("dor", "Card", map[string]any{"status": "ready"})
		clSet(u, "dor", clOn("warn", "AC written", "Estimated"), nil)
		u.login()
		u.openIssue(a.ID)
		if u.count(`.yt-cl[data-checklist=cf_dor]`) != 1 || u.count(`.yt-cl[data-checklist=cf_dod]`) != 0 {
			u.Errorf("блоки неверные")
		}
		if !u.jsBool(`document.querySelector(".yt-cl[data-checklist=cf_dor]").open`) {
			u.Errorf("Ready в To Do должен быть раскрыт")
		}
		u.open("/?project=dor&sprint=")
		u.wait("доска", fmt.Sprintf(`!!document.querySelector(%s)`, jsq(cardSel(a.ID))))
		if u.count(`.cl-badge[data-cl-badge=cf_dor]`) != 1 || u.count(`.cl-badge[data-cl-badge=cf_dod]`) != 0 {
			u.Errorf("значки неверные")
		}
		u.setValue(fmt.Sprintf(`select[data-status-of="%d"]`, a.ID), "done")
		u.wait("закрыта без диалога", u.inCol(a.ID, "done"))
		u.noDialog("только DoR")
	})
}

// Отметка и снятие на карточке: без перезагрузки, переживает её, n / m и значок обновляются, история пишет.
func TestBrowserChecklistTickDOSKA155(t *testing.T) {
	uiTest(t, func(u *U) {
		clProject(u, "tk", clOn("none", "A", "B"), clOn("none", "Tests green", "Docs", "Extra"))
		a := u.task("tk", "Tick me", map[string]any{"status": "doing"})
		u.login()
		u.openIssue(a.ID)
		if !u.jsBool(`document.querySelector(".yt-cl[data-checklist=cf_dod]").open`) {
			u.Errorf("Done в In Progress должен быть раскрыт")
		}
		if u.jsBool(`document.querySelector(".yt-cl[data-checklist=cf_dor]").open`) {
			u.Errorf("Ready после старта должен быть свёрнут")
		}
		if got := u.text(`.yt-cl[data-checklist=cf_dod] [data-cl-prog]`); got != "0 / 3" {
			u.Errorf("прогресс: %q", got)
		}
		if u.count(`.yt-cl[data-checklist=cf_dod] .cl-req`) != 2 {
			u.Errorf("обязательных отметок: %d", u.count(`.yt-cl[data-checklist=cf_dod] .cl-req`))
		}
		u.js(`window.__qaNoReload = 1`, nil)
		u.clickJS(`.yt-cl[data-checklist=cf_dod] input[data-cl-item=i1]`)
		u.wait("1 / 3", `document.querySelector(".yt-cl[data-checklist=cf_dod] [data-cl-prog]").textContent.trim() === "1 / 3"`)
		if !u.jsBool(`window.__qaNoReload === 1`) {
			u.Errorf("страница перезагрузилась")
		}
		u.clickJS(`.yt-cl[data-checklist=cf_dod] input[data-cl-item=i3]`)
		u.wait("2 / 3", `document.querySelector(".yt-cl[data-checklist=cf_dod] [data-cl-prog]").textContent.trim() === "2 / 3"`)
		u.open(fmt.Sprintf("/browse/%d", a.ID))
		u.wait("после перезагрузки", `document.querySelector(".yt-cl[data-checklist=cf_dod] [data-cl-prog]").textContent.trim() === "2 / 3"`)
		if !u.jsBool(`document.querySelector(".yt-cl[data-checklist=cf_dod] input[data-cl-item=i1]").checked`) {
			u.Errorf("отметка пропала после перезагрузки")
		}
		u.clickJS(`.yt-cl[data-checklist=cf_dod] input[data-cl-item=i1]`)
		u.wait("1 / 3 после снятия", `document.querySelector(".yt-cl[data-checklist=cf_dod] [data-cl-prog]").textContent.trim() === "1 / 3"`)
		hist := u.jsStr(`document.querySelector(".yt-activity").textContent`)
		for _, want := range []string{"☑ Tests green", "☑ Extra", "☐ Tests green"} {
			if !strings.Contains(hist, want) {
				u.Errorf("в истории нет %q", want)
			}
		}
		// Значок на доске обновляется автообновлением, без перезагрузки.
		u.open("/?project=tk&sprint=")
		u.wait("значок", `document.querySelector(".cl-badge[data-cl-badge=cf_dod]") && document.querySelector(".cl-badge[data-cl-badge=cf_dod]").textContent === "DoD 1/3"`)
		u.api("PATCH", fmt.Sprintf("/api/tasks/%d", a.ID), map[string]any{"fields": map[string]any{"cf_dod": map[string]any{"check": []string{"i1"}}}}, nil)
		u.wait("значок обновился", `document.querySelector(".cl-badge[data-cl-badge=cf_dod]").textContent === "DoD 2/3"`)
	})
}

func (u *U) clGet(key string) map[string]ChecklistView {
	var v map[string]ChecklistView
	u.api("GET", "/api/projects/"+key+"/checklists", nil, &v)
	return v
}

// Настройки: включить, добавить, переименовать, переставить, удалить, режим, сохранить; выключение прячет, но хранит.
func TestBrowserChecklistSettingsDOSKA155(t *testing.T) {
	uiTest(t, func(u *U) {
		clProject(u, "cfg", nil, nil)
		a := u.task("cfg", "Card", map[string]any{"status": "doing"})
		u.login()
		u.viewport(1440, 1000)
		u.open("/settings?cl=cfg")
		u.wait("редакторы", `document.querySelectorAll("[data-cl-editors] fieldset").length === 2`)
		dor := `[data-cl-editors] [data-cl=cf_dor] `
		u.clickJS(dor + `[data-cl-on]`)
		u.setValue(dor+`[data-cl-mode]`, "block")
		for _, tx := range []string{"First", "Second", "Third"} {
			u.clickJS(dor + `[data-cl-add]`)
			u.wait("поле пункта", fmt.Sprintf(`[...document.querySelectorAll(%s)].some((i) => i.value === "")`, jsq(dor+`[data-cl-text]`)))
			u.js(fmt.Sprintf(`(() => { const l = [...document.querySelectorAll(%s)]; const i = l[l.length - 1]; i.focus(); i.value = %s; i.dispatchEvent(new Event("input", {bubbles: true})); })()`, jsq(dor+`[data-cl-text]`), jsq(tx)), nil)
		}
		u.clickJS(dor + `li[data-i="0"] [data-cl-req]`)
		u.clickJS(dor + `li[data-i="2"] [data-cl-mv="-1"]`) // Third выше Second
		u.clickJS(dor + `li[data-i="0"] [data-cl-del]`)     // First убран
		u.js(fmt.Sprintf(`(() => { const i = document.querySelector(%s); i.value = "Third renamed"; i.dispatchEvent(new Event("input", {bubbles: true})); })()`, jsq(dor+`li[data-i="0"] [data-cl-text]`)), nil)
		u.clickJS(`[data-cl-save]`)
		u.waitToast("Checklists saved", false)
		got := u.clGet("cfg")["cf_dor"]
		if !got.Enabled || got.Mode != "block" || len(got.Items) != 2 || got.Items[0].Text != "Third renamed" || got.Items[1].Text != "Second" {
			u.Fatalf("сохранено не то: %+v", got)
		}
		if got.Items[0].ID == "" || got.Items[0].ID == got.Items[1].ID {
			u.Errorf("id пунктов: %+v", got.Items)
		}
		// Перезагрузка показывает то же.
		u.open("/settings?cl=cfg")
		u.wait("редакторы", `document.querySelectorAll("[data-cl-editors] [data-cl-text]").length === 2`)
		if v := u.jsStr(`[...document.querySelectorAll("[data-cl-editors] [data-cl=cf_dor] [data-cl-text]")].map((i) => i.value).join("|")`); v != "Third renamed|Second" {
			u.Errorf("после перезагрузки: %q", v)
		}
		if !u.jsBool(`document.querySelector("[data-cl-editors] [data-cl=cf_dor] [data-cl-on]").checked`) || u.jsStr(`document.querySelector("[data-cl-editors] [data-cl=cf_dor] [data-cl-mode]").value`) != "block" {
			u.Errorf("переключатель или режим не сохранились")
		}
		if dir := os.Getenv("DOSKA155_SHOTS"); dir != "" {
			os.MkdirAll(dir, 0o755)
			u.js(`document.querySelector("[data-checklists]").scrollIntoView()`, nil)
			u.shot(filepath.Join(dir, "settings-light.png"), 1440)
		}
		// Отметка, потом выключение: блок и значок исчезают, а пункты и отметка остаются.
		u.api("PATCH", fmt.Sprintf("/api/tasks/%d", a.ID), map[string]any{"fields": map[string]any{"cf_dor": map[string]any{"check": []string{got.Items[1].ID}}}}, nil)
		u.clickJS(`[data-cl-editors] [data-cl=cf_dor] [data-cl-on]`)
		u.clickJS(`[data-cl-save]`)
		u.wait("сохранено", `(() => { const t = document.getElementById("toast"); return t.classList.contains("show") && t.textContent.includes("saved"); })()`)
		u.openIssue(a.ID)
		if u.count(".yt-cl") != 0 {
			u.Errorf("блок остался при выключенном списке")
		}
		if v := u.clGet("cfg")["cf_dor"]; v.Enabled || len(v.Items) != 2 {
			u.Errorf("выключение потеряло пункты: %+v", v)
		}
		u.api("PUT", "/api/projects/cfg/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "block", "items": got.Items}}, nil)
		u.openIssue(a.ID)
		if !u.jsBool(fmt.Sprintf(`document.querySelector(%s).checked`, jsq(`.yt-cl[data-checklist=cf_dor] input[data-cl-item="`+got.Items[1].ID+`"]`))) {
			u.Errorf("отметка потерялась при выключении")
		}
	})
}

// warn: диалог со списком, Cancel оставляет задачу, Confirm переводит — на доске (drag и select),
// странице задачи, панели списка и планировании. На доске нет колонки Backlog, поэтому там DoD, в остальных DoR.
func TestBrowserChecklistWarnDialogDOSKA155(t *testing.T) {
	uiTest(t, func(u *U) {
		clProject(u, "wn", nil, nil)
		sp := u.sprint("wn", "Sprint W", nil)
		u.startSprint(sp.ID)
		a := u.task("wn", "Drag me", map[string]any{"status": "ready"})
		b := u.task("wn", "Select me", map[string]any{"status": "ready"})
		c := u.task("wn", "Issue page", nil)
		d := u.task("wn", "Bulk one", nil)
		e := u.task("wn", "Bulk two", nil)
		f := u.task("wn", "Plan me", nil)
		clSet(u, "wn", clOn("warn", "AC written", "Estimated", "Optional"), clOn("warn", "Tests green", "Docs", "Extra"))
		u.login()
		u.viewport(1440, 900)

		u.open("/?project=wn&sprint=")
		u.wait("доска", u.inCol(a.ID, "ready"))
		u.planDrag(cardSel(a.ID), `.board .col[data-drop-status="done"]`, 0.5)
		dlg := u.ackDialog()
		for _, want := range []string{"2 items not met", "move anyway?", "DoD", "Tests green", "Docs"} {
			if !strings.Contains(dlg, want) {
				u.Errorf("в диалоге нет %q: %q", want, dlg)
			}
		}
		if strings.Contains(dlg, "Extra") {
			u.Errorf("необязательный пункт в диалоге: %q", dlg)
		}
		if dir := os.Getenv("DOSKA155_SHOTS"); dir != "" {
			os.MkdirAll(dir, 0o755)
			u.shot(filepath.Join(dir, "warn-dialog-light.png"), 1440)
		}
		u.clickJS(`#ack-dialog [data-ack-no]`)
		u.wait("диалог закрыт", `!document.querySelector("#ack-dialog")`)
		if st := u.get(a.ID).Status; st != "ready" {
			u.Errorf("после Cancel статус %q", st)
		}
		u.planDrag(cardSel(a.ID), `.board .col[data-drop-status="done"]`, 0.5)
		u.ackDialog()
		u.clickJS(`#ack-dialog [data-ack-yes]`)
		u.wait("перешла", u.inCol(a.ID, "done"))
		if u.get(a.ID).Status != "done" {
			u.Errorf("после Confirm статус %q", u.get(a.ID).Status)
		}
		// select
		u.setValue(fmt.Sprintf(`select[data-status-of="%d"]`, b.ID), "done")
		u.ackDialog()
		u.clickJS(`#ack-dialog [data-ack-no]`)
		u.wait("select вернулся", fmt.Sprintf(`document.querySelector('select[data-status-of="%d"]').value === "ready"`, b.ID))
		u.setValue(fmt.Sprintf(`select[data-status-of="%d"]`, b.ID), "done")
		u.ackDialog()
		u.clickJS(`#ack-dialog [data-ack-yes]`)
		u.wait("закрыта", u.inCol(b.ID, "done"))

		// страница задачи: не «задачу поменяли»
		u.openIssue(c.ID)
		u.js(`void TBIssue.patch({status: "ready"}, "ok", "status")`, nil)
		if dlg := u.ackDialog(); !strings.Contains(dlg, "AC written") {
			u.Errorf("диалог на странице задачи: %q", dlg)
		}
		if strings.Contains(u.toast(), "Not saved") {
			u.Errorf("показано «Not saved»: %q", u.toast())
		}
		u.clickJS(`#ack-dialog [data-ack-no]`)
		u.wait("диалог закрыт", `!document.querySelector("#ack-dialog")`)
		if st := u.get(c.ID).Status; st != "todo" {
			u.Errorf("после Cancel статус %q", st)
		}
		u.js(`void TBIssue.patch({status: "ready"}, "ok", "status")`, nil)
		u.ackDialog()
		u.clickJS(`#ack-dialog [data-ack-yes]`)
		u.wait("статус сменился", `document.querySelector(".yt-fields .fr[data-field=status] .pill").textContent.trim() === "To Do"`)

		// пакетная панель списка: обе задачи в одном диалоге
		u.open("/search?jql=" + "project%20%3D%20wn%20AND%20summary%20~%20Bulk")
		u.wait("список", `document.querySelectorAll("tr.yt-row").length === 2`)
		u.clickJS(fmt.Sprintf(`tr.yt-row[data-id="%d"] input.pick`, d.ID))
		u.clickJS(fmt.Sprintf(`tr.yt-row[data-id="%d"] input.pick`, e.ID))
		u.setValue(`[data-bulk-select]`, "category:active")
		u.clickJS(`[data-bulk-apply]`)
		dlg = u.ackDialog()
		if !strings.Contains(dlg, "4 items not met") || strings.Count(dlg, "AC written") != 2 {
			u.Errorf("диалог пакета: %q", dlg)
		}
		u.clickJS(`#ack-dialog [data-ack-no]`)
		u.wait("диалог закрыт", `!document.querySelector("#ack-dialog")`)
		if u.get(d.ID).Status != "todo" || u.get(e.ID).Status != "todo" {
			u.Errorf("пакет сдвинулся после Cancel")
		}
		u.clickJS(`[data-bulk-apply]`)
		u.ackDialog()
		u.clickJS(`#ack-dialog [data-ack-yes]`)
		u.wait("пакет применён", `(() => { const t = document.getElementById("toast"); return t.classList.contains("show") && !t.classList.contains("bad"); })()`)
		if u.get(d.ID).Status != "ready" || u.get(e.ID).Status != "ready" {
			u.Errorf("пакет не применился после Confirm")
		}

		// планирование
		u.open(fmt.Sprintf("/sprints/plan?sprint=%d&project=wn", sp.ID))
		u.wait("план", fmt.Sprintf(`!!document.querySelector('button[data-plan-add="%d"]')`, f.ID))
		u.clickJS(fmt.Sprintf(`button[data-plan-add="%d"]`, f.ID))
		u.ackDialog()
		u.clickJS(`#ack-dialog [data-ack-no]`)
		u.wait("диалог закрыт", `!document.querySelector("#ack-dialog")`)
		if s := u.get(f.ID); s.SprintName != "" {
			u.Errorf("задача в спринте после Cancel: %q", s.SprintName)
		}
		u.clickJS(fmt.Sprintf(`button[data-plan-add="%d"]`, f.ID))
		u.ackDialog()
		u.clickJS(`#ack-dialog [data-ack-yes]`)
		u.wait("в спринте", fmt.Sprintf(`!!document.querySelector('.sp-panel[data-plan-side=sprint] .sp-row[data-id="%d"]')`, f.ID))
	})
}

// block: отказ с пунктами в тосте, ничего не двигается и диалога нет — доска, select, пакет.
func TestBrowserChecklistBlockDOSKA155(t *testing.T) {
	uiTest(t, func(u *U) {
		clProject(u, "bl", nil, nil)
		a := u.task("bl", "Drag me", map[string]any{"status": "ready"})
		b := u.task("bl", "Select me", map[string]any{"status": "ready"})
		c := u.task("bl", "Bulk me", map[string]any{"status": "ready"})
		clSet(u, "bl", nil, clOn("block", "Tests green", "Docs"))
		u.login()
		u.open("/?project=bl&sprint=")
		u.wait("доска", u.inCol(a.ID, "ready"))
		u.planDrag(cardSel(a.ID), `.board .col[data-drop-status="done"]`, 0.5)
		u.waitToast("Tests green", true)
		if st := u.get(a.ID).Status; st != "ready" {
			u.Errorf("block пропустил drag: %q", st)
		}
		u.setValue(fmt.Sprintf(`select[data-status-of="%d"]`, b.ID), "done")
		u.waitToast("Docs", true)
		if st := u.get(b.ID).Status; st != "ready" {
			u.Errorf("block пропустил select: %q", st)
		}
		u.open("/search?jql=" + "project%20%3D%20bl%20AND%20summary%20~%20Bulk")
		u.wait("список", `document.querySelectorAll("tr.yt-row").length === 1`)
		u.clickJS(fmt.Sprintf(`tr.yt-row[data-id="%d"] input.pick`, c.ID))
		u.setValue(`[data-bulk-select]`, "category:done")
		u.clickJS(`[data-bulk-apply]`)
		u.waitToast("Tests green", true)
		if st := u.get(c.ID).Status; st != "ready" {
			u.Errorf("block пропустил пакет: %q", st)
		}
		u.noDialog("block")
	})
}

// Без кириллицы в английском интерфейсе: блоки, значки, настройки и диалог.
func TestBrowserChecklistEnglishOnlyDOSKA155(t *testing.T) {
	uiTest(t, func(u *U) {
		clProject(u, "en", nil, nil)
		a := u.task("en", "Card", map[string]any{"status": "ready"})
		clSet(u, "en", clOn("warn", "AC written", "Estimated"), clOn("warn", "Tests green", "Docs"))
		u.login()
		cyr := func(sel string) string {
			return fmt.Sprintf(`(() => { const m = [...document.querySelectorAll(%s)].map((e) => e.innerText.match(/.{0,20}[Ѐ-ӿ]+.{0,20}/)).find(Boolean); return m ? m[0] : ""; })()`, jsq(sel))
		}
		u.openIssue(a.ID)
		if u.count(".yt-cl") != 2 {
			u.Errorf("блоков %d", u.count(".yt-cl"))
		}
		if m := u.jsStr(cyr(".yt-cl")); m != "" {
			u.Errorf("кириллица в блоках карточки: %q", m)
		}
		u.open("/settings?cl=en")
		u.wait("редакторы", `document.querySelectorAll("[data-cl-editors] fieldset").length === 2`)
		if m := u.jsStr(cyr("[data-checklists]")); m != "" {
			u.Errorf("кириллица в настройках: %q", m)
		}
		u.open("/?project=en&sprint=")
		u.wait("доска", u.inCol(a.ID, "ready"))
		if u.count(".cl-badge") != 2 {
			u.Errorf("значков %d", u.count(".cl-badge"))
		}
		if m := u.jsStr(cyr(".cl-badge")); m != "" {
			u.Errorf("кириллица в значках: %q", m)
		}
		u.setValue(fmt.Sprintf(`select[data-status-of="%d"]`, a.ID), "done")
		u.ackDialog()
		if m := u.jsStr(cyr("#ack-dialog")); m != "" {
			u.Errorf("кириллица в диалоге: %q", m)
		}
	})
}

// Снимки: страница задачи с блоками и настройки проекта, 1440, светлая тема. Только с DOSKA155_SHOTS=каталог.
func TestBrowserChecklistShotsDOSKA155(t *testing.T) {
	dir := os.Getenv("DOSKA155_SHOTS")
	if dir == "" {
		t.Skip("DOSKA155_SHOTS не задан")
	}
	os.MkdirAll(dir, 0o755)
	uiTest(t, func(u *U) {
		clProject(u, "shot", nil, nil)
		a := u.task("shot", "Checklists on the card", map[string]any{"status": "doing", "estimate": 3, "description": "Both lists are enabled in this project."})
		clSet(u, "shot", clOn("warn", "Acceptance criteria are checkable items", "Platform label, epic and estimate are set", "Spec link, or «no spec impact» stated", "Dependencies are linked as blocked_by"),
			clOn("block", "Review passed: no BLOCKER or SHOULD-FIX", "Tests are green, with numbers", "Autotests for the new behaviour are added", "Docs are updated"))
		u.api("PATCH", fmt.Sprintf("/api/tasks/%d", a.ID), map[string]any{"fields": map[string]any{
			"cf_dor": map[string]any{"check": []string{"i1", "i2", "i3"}},
			"cf_dod": map[string]any{"check": []string{"i1"}}}}, nil)
		u.login()
		u.viewport(1440, 1000)
		u.dark(false)
		u.openIssue(a.ID)
		u.js(`document.querySelector(".yt-cl[data-checklist=cf_dor]").open = true`, nil)
		u.shot(filepath.Join(dir, "issue-light.png"), 1440)
		u.open("/settings?cl=shot")
		u.wait("редакторы", `document.querySelectorAll("[data-cl-editors] [data-cl-text]").length === 8`)
		u.js(`document.querySelector("[data-checklists]").scrollIntoView()`, nil)
		u.shot(filepath.Join(dir, "settings-light.png"), 1440)
	})
}

// Удалённый пункт и новый с тем же текстом: id разные, отметка не наследуется, warn его требует.
func TestBrowserChecklistRecreatedItemDOSKA155(t *testing.T) {
	uiTest(t, func(u *U) {
		clProject(u, "rc", nil, nil)
		a := u.task("rc", "Card", map[string]any{"status": "doing"})
		clSet(u, "rc", nil, &ChecklistCfg{Enabled: true, Mode: "warn", Items: []ChecklistItem{{ID: "tests", Text: "Тесты", Required: true}}})
		u.api("PATCH", fmt.Sprintf("/api/tasks/%d", a.ID), map[string]any{"fields": map[string]any{"cf_dod": map[string]any{"check": []string{"tests"}}}}, nil)
		u.login()
		u.open("/settings?cl=rc")
		u.wait("редактор", `document.querySelectorAll("[data-cl-editors] [data-cl=cf_dod] [data-cl-text]").length === 1`)
		dod := `[data-cl-editors] [data-cl=cf_dod] `
		u.clickJS(dod + `li[data-i="0"] [data-cl-del]`)
		u.clickJS(dod + `[data-cl-add]`)
		u.js(fmt.Sprintf(`(() => { const i = document.querySelector(%s); i.value = "Тесты"; i.dispatchEvent(new Event("input", {bubbles: true})); })()`, jsq(dod+`li[data-i="0"] [data-cl-text]`)), nil)
		u.js(`document.querySelector("[data-cl-editors] [data-cl=cf_dod] [data-cl-req]").click()`, nil)
		u.clickJS(`[data-cl-save]`)
		u.waitToast("Checklists saved", false)
		it := u.clGet("rc")["cf_dod"].Items
		if len(it) != 1 || it[0].ID == "tests" || it[0].ID == "" {
			u.Fatalf("id нового пункта: %+v", it)
		}
		u.openIssue(a.ID)
		if got := u.text(`.yt-cl[data-checklist=cf_dod] [data-cl-prog]`); got != "0 / 1" {
			u.Errorf("новый пункт унаследовал отметку: %q", got)
		}
		u.js(`void TBIssue.patch({status: "done"}, "ok", "status")`, nil)
		if dlg := u.ackDialog(); !strings.Contains(dlg, "1 item not met") {
			u.Errorf("warn не потребовал новый пункт: %q", dlg)
		}
	})
}

// Палитра команд в режиме warn: предпросмотр проходит, Apply спрашивает и переводит; отказ оставляет задачу.
func TestBrowserChecklistCommandPaletteDOSKA155(t *testing.T) {
	uiTest(t, func(u *U) {
		clProject(u, "cp", nil, nil)
		a := u.task("cp", "Palette one", map[string]any{"status": "ready"})
		clSet(u, "cp", nil, clOn("warn", "Tests; green", "Docs"))
		u.login()
		u.viewport(1440, 900)
		u.open("/search?jql=project+%3D+cp")
		u.wait("список", `document.querySelectorAll("table.yt-tbl tbody tr.yt-row").length === 1`)
		u.cmdPick(a.ID)
		u.key("Ctrl+Alt+J")
		u.wait("окно", `!!document.querySelector("`+cmdBox+`")`)
		u.cmdType("state done")
		u.wait("предпросмотр", `document.getElementById("cmd-root").dataset.state === "ok"`)
		u.clickJS(cmdBox + ` footer .primary`)
		dlg := u.ackDialog()
		if !strings.Contains(dlg, "2 items not met") || !strings.Contains(dlg, "Tests; green") {
			u.Errorf("диалог палитры: %q", dlg)
		}
		u.clickJS(`#ack-dialog [data-ack-no]`)
		u.wait("диалог закрыт", `!document.querySelector("#ack-dialog")`)
		if u.get(a.ID).Status != "ready" || u.count(cmdBox) != 1 {
			u.Errorf("после отказа: статус %q, окон %d", u.get(a.ID).Status, u.count(cmdBox))
		}
		u.clickJS(cmdBox + ` footer .primary`)
		u.ackDialog()
		u.clickJS(`#ack-dialog [data-ack-yes]`)
		u.wait("применено", `!document.querySelector(".yt-cmd")`)
		if u.get(a.ID).Status != "done" {
			u.Errorf("палитра не перевела: %q", u.get(a.ID).Status)
		}
	})
}
