//go:build ui

package web

// UI чеклистов DoR/DoD — блоки на карточке, значки, настройки проекта, диалог warn.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// clList — список для clSet: режим и тексты пунктов, которые получит каждая задача проекта (id i1, i2…,
// первые два обязательные).
type clList struct {
	mode  string
	texts []string
}

func clOn(mode string, texts ...string) *clList { return &clList{mode, texts} }

// clProject — проект с процессом доски; списки задаются, незаданный остаётся выключенным.
func clProject(u *U, key string, dor, dod *clList) {
	wf := u.workflow("DoRDoD "+key, laneStatuses, nil)
	u.projectWithWorkflow(key, strings.ToUpper(key), wf)
	clSet(u, key, dor, dod)
}

// clSet включает списки и кладёт их пункты в уже созданные задачи проекта — прямо в tasks.custom,
// чтобы id были предсказуемы.
func clSet(u *U, key string, dor, dod *clList) {
	body := map[string]any{}
	lists := map[string]*clList{}
	for f, l := range map[string]*clList{"cf_dor": dor, "cf_dod": dod} {
		if l != nil {
			body[f] = map[string]any{"enabled": true, "mode": l.mode}
			lists[f] = l
		}
	}
	if len(body) == 0 {
		return
	}
	u.api("PUT", "/api/projects/"+key+"/checklists", body, nil)
	rows, err := u.st.DB.Query(`SELECT id, custom FROM tasks WHERE project = ?`, key)
	if err != nil {
		u.Fatalf("задачи проекта: %v", err)
	}
	type row struct {
		id     int64
		custom string
	}
	var rs []row
	for rows.Next() {
		var r row
		rows.Scan(&r.id, &r.custom)
		rs = append(rs, r)
	}
	rows.Close()
	for _, r := range rs {
		custom := map[string]any{}
		json.Unmarshal([]byte(r.custom), &custom)
		for f, l := range lists {
			var items []store.ChecklistItemState
			for i, tx := range l.texts {
				items = append(items, store.ChecklistItemState{ID: fmt.Sprintf("i%d", i+1), Text: tx, Required: i < 2})
			}
			custom[f] = items
		}
		b, _ := json.Marshal(custom)
		if _, err := u.st.DB.Exec(`UPDATE tasks SET custom = ? WHERE id = ?`, string(b), r.id); err != nil {
			u.Fatalf("пункты задачи: %v", err)
		}
	}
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
		u.open("/settings/projects/off")
		u.wait("настройки", `document.querySelectorAll("[data-cl-editors] [data-cl]").length === 2`)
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
		clProject(u, "dod", nil, nil)
		a := u.task("dod", "Card", map[string]any{"status": "ready"})
		b := u.task("dod", "Leaves backlog", nil)
		clSet(u, "dod", nil, clOn("warn", "Tests green", "Docs", "Extra"))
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
		clProject(u, "tk", nil, nil)
		a := u.task("tk", "Tick me", map[string]any{"status": "doing"})
		clSet(u, "tk", clOn("none", "A", "B"), clOn("none", "Tests green", "Docs", "Extra"))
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

func (u *U) clGet(key string) map[string]store.ChecklistView {
	var v map[string]store.ChecklistView
	u.api("GET", "/api/projects/"+key+"/checklists", nil, &v)
	return v
}

// Настройки: только переключатель и режим; выключение прячет блок, пункты задачи остаются.
func TestBrowserChecklistSettingsDOSKA155(t *testing.T) {
	uiTest(t, func(u *U) {
		clProject(u, "cfg", nil, nil)
		a := u.task("cfg", "Card", map[string]any{"status": "doing"})
		u.login()
		u.viewport(1440, 1000)
		u.open("/settings/projects/cfg")
		u.wait("редакторы", `document.querySelectorAll("[data-cl-editors] [data-cl]").length === 2`)
		if n := u.count("[data-cl-editors] input:not([type=checkbox]), [data-cl-editors] [data-cl-add]"); n != 0 {
			u.Errorf("в настройках остался редактор пунктов: %d полей", n)
		}
		dor := `[data-cl-editors] [data-cl=cf_dor] `
		u.clickJS(dor + `[data-cl-on]`)
		u.setValue(dor+`[data-cl-mode]`, "block")
		u.clickJS(`[data-cl-save]`)
		u.waitToast("Checklists saved", false)
		if got := u.clGet("cfg")["cf_dor"]; !got.Enabled || got.Mode != "block" {
			u.Fatalf("сохранено не то: %+v", got)
		}
		u.open("/settings/projects/cfg")
		u.wait("редакторы", `document.querySelectorAll("[data-cl-editors] [data-cl]").length === 2`)
		if !u.jsBool(`document.querySelector("[data-cl-editors] [data-cl=cf_dor] [data-cl-on]").checked`) || u.jsStr(`document.querySelector("[data-cl-editors] [data-cl=cf_dor] [data-cl-mode]").value`) != "block" {
			u.Errorf("переключатель или режим не сохранились")
		}
		if dir := os.Getenv("DOSKA155_SHOTS"); dir != "" {
			os.MkdirAll(dir, 0o755)
			u.js(`document.querySelector("[data-checklists]").scrollIntoView()`, nil)
			u.shot(filepath.Join(dir, "settings-light.png"), 1440)
		}
		// Пустой список задачи: блок есть, значка нет.
		u.openIssue(a.ID)
		if u.count(`.yt-cl[data-checklist=cf_dor] .cl-empty`) != 1 {
			u.Errorf("нет подсказки пустого списка")
		}
		clSet(u, "cfg", clOn("block", "One", "Two"), nil)
		u.api("PATCH", fmt.Sprintf("/api/tasks/%d", a.ID), map[string]any{"fields": map[string]any{"cf_dor": map[string]any{"check": []string{"i2"}}}}, nil)
		u.open("/settings/projects/cfg")
		u.wait("редакторы", `document.querySelectorAll("[data-cl-editors] [data-cl]").length === 2`)
		u.clickJS(`[data-cl-editors] [data-cl=cf_dor] [data-cl-on]`)
		u.clickJS(`[data-cl-save]`)
		u.waitToast("Checklists saved", false)
		u.openIssue(a.ID)
		if u.count(".yt-cl") != 0 {
			u.Errorf("блок остался при выключенном списке")
		}
		u.api("PUT", "/api/projects/cfg/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "block"}}, nil)
		u.openIssue(a.ID)
		if !u.jsBool(`document.querySelector(".yt-cl[data-checklist=cf_dor] input[data-cl-item=i2]").checked`) {
			u.Errorf("пункты или отметка потерялись при выключении")
		}
	})
}

// warn: диалог со списком, Cancel оставляет задачу, Confirm переводит — на доске
// (drag и select), странице задачи, панели списка и планировании.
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
		u.open("/settings/projects/en")
		u.wait("редакторы", `document.querySelectorAll("[data-cl-editors] [data-cl]").length === 2`)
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
		u.open("/settings/projects/shot")
		u.wait("редакторы", `document.querySelectorAll("[data-cl-editors] [data-cl]").length === 2`)
		u.js(`document.querySelector("[data-checklists]").scrollIntoView()`, nil)
		u.shot(filepath.Join(dir, "settings-light.png"), 1440)
	})
}

// Пункты пишутся на странице задачи: новая задача пуста, добавить (Enter, обязательный), переименовать,
// сделать обязательным, переставить, удалить; значок появляется только с пунктами; история пишет.
func TestBrowserChecklistPerIssueEdit(t *testing.T) {
	uiTest(t, func(u *U) {
		clProject(u, "pi", nil, nil)
		u.api("PUT", "/api/projects/pi/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "warn"}}, nil)
		a := u.task("pi", "Card", map[string]any{"status": "doing"})
		b := u.task("pi", "Other", map[string]any{"status": "doing"})
		u.login()
		u.viewport(1440, 1000)
		u.open("/?project=pi&sprint=")
		u.wait("доска", fmt.Sprintf(`!!document.querySelector(%s)`, jsq(cardSel(a.ID))))
		if n := u.count(".cl-badge"); n != 0 {
			u.Errorf("значок у пустого списка: %d", n)
		}
		u.openIssue(a.ID)
		dod := `.yt-cl[data-checklist=cf_dod] `
		if u.count(dod+".cl-empty") != 1 || u.count(dod+".cl-item") != 0 {
			u.Fatalf("новая задача не пуста")
		}
		items := func() string {
			return u.jsStr(`[...document.querySelectorAll(".yt-cl[data-checklist=cf_dod] .cl-item")].map((li) => li.querySelector(".cl-text").textContent + (li.querySelector(".cl-req") ? "*" : "")).join("|")`)
		}
		add := func(text string, req bool) {
			u.js(fmt.Sprintf(`(() => { const f = document.querySelector(%s); f.elements.text.value = %s; f.elements.required.checked = %v; f.requestSubmit(); })()`, jsq(dod+"[data-cl-add]"), jsq(text), req), nil)
			u.wait("пункт "+text, fmt.Sprintf(`[...document.querySelectorAll(".yt-cl[data-checklist=cf_dod] .cl-text")].some((s) => s.textContent === %s)`, jsq(text)))
		}
		add("Tests green", true)
		if !u.jsBool(`document.activeElement === document.querySelector(".yt-cl[data-checklist=cf_dod] [data-cl-add] input[name=text]")`) {
			u.Errorf("фокус не вернулся в поле добавления")
		}
		add("Docs", false)
		add("Extra", false)
		if got := items(); got != "Tests green*|Docs|Extra" {
			u.Fatalf("после добавления: %q", got)
		}
		row := func(i int) string { return fmt.Sprintf(`%s.cl-item[data-cl-pos="%d"] `, dod, i) }
		u.clickJS(row(1) + `[data-cl-act=edit]`)
		u.wait("поле правки", `!!document.querySelector(".cl-edit-in")`)
		u.js(`(() => { const i = document.querySelector(".cl-edit-in"); i.value = "Docs updated"; i.dispatchEvent(new KeyboardEvent("keydown", {key: "Enter", bubbles: true})); })()`, nil)
		u.wait("переименован", `[...document.querySelectorAll(".yt-cl[data-checklist=cf_dod] .cl-text")].some((s) => s.textContent === "Docs updated")`)
		u.clickJS(row(1) + `[data-cl-act=req]`)
		u.wait("обязательный", `document.querySelectorAll(".yt-cl[data-checklist=cf_dod] .cl-req").length === 2`)
		u.clickJS(row(2) + `[data-cl-act=up]`)
		u.wait("переставлен", `document.querySelector(".yt-cl[data-checklist=cf_dod] .cl-item[data-cl-pos='1'] .cl-text").textContent === "Extra"`)
		u.clickJS(row(0) + `[data-cl-act=del]`)
		u.wait("удалён", `document.querySelectorAll(".yt-cl[data-checklist=cf_dod] .cl-item").length === 2`)
		if got := items(); got != "Extra|Docs updated*" {
			u.Errorf("итог: %q", got)
		}
		if got := u.text(dod + `[data-cl-prog]`); got != "0 / 2" {
			u.Errorf("прогресс: %q", got)
		}
		hist := u.jsStr(`document.querySelector(".yt-activity").textContent`)
		for _, want := range []string{"+ Tests green", "Docs → Docs updated", "− Tests green", "↕ Extra"} {
			if !strings.Contains(hist, want) {
				u.Errorf("в истории нет %q", want)
			}
		}
		// Чужая задача не задета; warn требует обязательный пункт этой задачи.
		if v := u.get(b.ID).Fields["cf_dod"]; v == nil || len(v.Items) != 0 {
			u.Errorf("пункты утекли в другую задачу: %+v", v)
		}
		u.js(`void TBIssue.patch({status: "done"}, "ok", "status")`, nil)
		if dlg := u.ackDialog(); !strings.Contains(dlg, "Docs updated") || strings.Contains(dlg, "Extra") {
			u.Errorf("диалог warn: %q", dlg)
		}
		if dir := os.Getenv("DOSKA155_SHOTS"); dir != "" {
			os.MkdirAll(dir, 0o755)
			u.shot(filepath.Join(dir, "issue-edit-light.png"), 1440)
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
