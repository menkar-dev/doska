//go:build ui

package web

import (
	"strings"
	"testing"
)

// what is in sight: an element that is not laid out has no offsetParent
func (u *U) seen(sel string) bool {
	return u.jsBool(`[...document.querySelectorAll(` + jsq(sel) + `)].some((e) => e.getClientRects().length > 0)`)
}

// the empty fields of the issue are one press away
func (u *U) unfoldFields() {
	u.wait("кнопка пустых полей", `document.querySelector("[data-more-fields]")`)
	if !u.jsBool(`document.querySelector("[data-more-fields]").getAttribute("aria-expanded") === "true"`) {
		u.js(`document.querySelector("[data-more-fields]").click()`, nil)
	}
}

const fieldRowsSeen = `[...document.querySelectorAll(".yt-fields .fr")].filter((r) => r.getClientRects().length).map((r) => r.dataset.field).join()`

func TestBrowserIssueEmptyFieldsFold(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("fo", "Fold")
		tk := u.task("fo", "Bare task", map[string]any{"estimate": 3})
		u.login()
		u.viewport(1440, 900)
		u.open("/t/" + id(tk.ID))
		if got := u.jsStr(fieldRowsSeen); got != "project,type,status,priority,reporter,estimate" {
			u.Errorf("в виду: %s", got)
		}
		if got := u.text("[data-more-fields] .wide"); !strings.HasSuffix(got, "empty fields") {
			u.Errorf("кнопка: %q", got)
		}
		// keyboard: one press unfolds, the next opens the field
		u.js(`document.querySelector("[data-more-fields]").focus()`, nil)
		u.key("Enter")
		u.wait("развёрнуто", `document.querySelector(".fr[data-field=due]").getClientRects().length > 0`)
		u.js(`document.querySelector(".fr[data-field=due]").focus()`, nil)
		u.key("Enter")
		u.wait("выбор даты", `document.querySelector(".fr[data-field=due] .yt-pop input")`)
		u.setValue(`.fr[data-field=due] .yt-pop input`, "2030-01-02")
		u.key("Enter")
		u.wait("дата в панели", `document.querySelector(".fr[data-field=due] .v").textContent.includes("2030")`)
		if !u.seen(".fr[data-field=value]") {
			u.Errorf("после перечитывания поля свернулись")
		}
		u.open("/t/" + id(tk.ID))
		if u.seen(".fr[data-field=value]") || !u.seen(".fr[data-field=due]") {
			u.Errorf("новая страница: пустое свёрнуто, заполненное в виду")
		}

		u.viewport(390, 844)
		u.open("/t/" + id(tk.ID))
		if got := u.jsStr(fieldRowsSeen); got != "status,priority,assignee,sprint" {
			u.Errorf("телефон, в виду: %s", got)
		}
		u.click("[data-more-fields]")
		u.wait("все поля", `document.querySelector(".fr[data-field=value]").getClientRects().length > 0`)
		if u.jsBool(`document.documentElement.scrollWidth > innerWidth`) {
			u.Errorf("телефон: горизонтальная прокрутка")
		}
	})
}

func TestBrowserIssueEmptySectionsFold(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("se", "Sections")
		u.api("PUT", "/api/v1/projects/se/checklists", map[string]any{"cf_dor": map[string]any{"enabled": true, "mode": "warn"}, "cf_dod": map[string]any{"enabled": true, "mode": "warn"}}, nil)
		tk := u.task("se", "Empty one", nil)
		u.login()
		u.viewport(1440, 900)
		u.open("/t/" + id(tk.ID))
		for _, sel := range []string{".yt-checklists .yt-cl", "[aria-label=Links]", "[aria-label=Subtasks]", "[aria-label=Attachments]"} {
			if u.seen(sel) {
				u.Errorf("пустой раздел в виду: %s", sel)
			}
		}
		for _, sel := range []string{`[data-unfold=cf_dor]`, `[data-unfold=cf_dod]`, `[data-unfold=link]`, ".yt-addrow [data-new=issue]", ".yt-attach", ".yt-addrow [data-add-refs]", "[data-unfold=code]"} {
			if !u.seen(sel) {
				u.Errorf("нет кнопки %s", sel)
			}
		}
		dod := `.yt-cl[data-checklist=cf_dod] `
		u.click("[data-unfold=cf_dod]")
		u.wait("поле пункта в фокусе", `document.activeElement.matches(`+jsq(dod+"input[name=text]")+`)`)
		u.typeText("half typed")
		u.patch(tk.ID, map[string]any{"title": "Renamed meanwhile"})
		u.js(`void TB.refresh()`, nil) // typing holds the automatic one back
		u.wait("страница перечитана", `document.querySelector(".yt-summary").textContent === "Renamed meanwhile"`)
		if !u.seen(dod+"input[name=text]") || u.jsStr(`document.querySelector(`+jsq(dod+"input[name=text]")+`).value`) != "half typed" {
			u.Errorf("развёрнутый раздел или набранный текст потерян при обновлении")
		}
		u.key("Enter")
		u.wait("пункт добавлен", `document.querySelector(`+jsq(dod+".cl-item")+`)`)
		u.wait("раздел остался, форма в фокусе", `document.activeElement.matches(`+jsq(dod+"input[name=text]")+`)`)

		u.click("[data-unfold=link]")
		u.wait("форма связи и выбор задачи", `document.querySelector(".yt-add-link").open && document.querySelector(".combo")`)
		u.key("Escape")
		u.click("[data-unfold=code]")
		u.wait("раздел кода", `document.querySelector("[data-fold=code]").getClientRects().length > 0`)
	})
}

func TestBrowserIssueSprintKeysUnfold(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("sk", "Keys")
		cur := u.sprint("sk", "Sprint 1", nil)
		u.startSprint(cur.ID)
		tk := u.task("sk", "Waits for a sprint", nil)
		u.login()
		u.viewport(1440, 900)
		u.open("/t/" + id(tk.ID))
		if u.seen(".fr[data-field=sprint]") {
			u.Fatalf("пустой спринт в виду")
		}
		u.js(`document.dispatchEvent(new KeyboardEvent("keydown", { key: "S", code: "KeyS", shiftKey: true, bubbles: true }))`, nil)
		u.wait("выбор спринта открыт", `document.querySelector(".fr[data-field=sprint] .yt-pop .opt")`)
		u.key("Escape")
		u.open("/t/" + id(tk.ID))
		u.key("s")
		u.waitToast("Sprint 1", false)
		u.wait("спринт в панели", `document.querySelector(".fr[data-field=sprint] .v").textContent.includes("Sprint 1")`)
		if got := u.get(tk.ID); got.SprintID == nil || *got.SprintID != cur.ID {
			u.Errorf("спринт не тот: %v", got.SprintID)
		}

		// out of the sprint through the field: named, and undone from the toast
		u.click(".fr[data-field=sprint]")
		u.click(`.fr[data-field=sprint] .yt-pop .opt[data-value=""]`)
		u.waitToast("left Sprint 1", false)
		u.click("#toast .toast-undo")
		u.waitToast("Undone", false)
		if got := u.get(tk.ID); got.SprintID == nil || *got.SprintID != cur.ID {
			u.Errorf("the sprint is not back: %v", got.SprintID)
		}
	})
}

func TestBrowserIssueUnmetRequiredNeverFolded(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("rq", "Required")
		u.api("PUT", "/api/v1/projects/rq/checklists", map[string]any{"cf_dod": map[string]any{"enabled": true, "mode": "warn"}}, nil)
		tk := u.task("rq", "In the backlog", nil)
		u.patch(tk.ID, map[string]any{"fields": map[string]any{"cf_dod": map[string]any{"add": []any{map[string]any{"text": "must", "required": true}, map[string]any{"text": "may"}}}}})
		u.login()
		u.viewport(1440, 900)
		u.open("/t/" + id(tk.ID))
		// in the backlog DoD is collapsed by the stage, unless something required is unmet
		if !u.seen(".yt-cl[data-checklist=cf_dod] .cl-item") {
			u.Errorf("невыполненный обязательный пункт свёрнут")
		}
		if got := u.count(".cl-opt"); got != 1 {
			u.Errorf("отметок «optional»: %d", got)
		}
	})
}

// grouping sits behind its button on the backlog
func (u *U) openGroup() {
	u.wait("кнопка группировки", `document.querySelector("[data-panel-toggle=bl-group]") || document.querySelector("[data-group-current]")`)
	u.js(`(() => { const b = document.querySelector("[data-panel-toggle=bl-group]"); if (b && b.getAttribute("aria-expanded") !== "true") b.click(); })()`, nil)
}
