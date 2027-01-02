//go:build ui

package web

import "testing"

const createSeen = `[...document.querySelector("#dlg-issue form").elements].filter((e) => e.name && e.getClientRects().length).map((e) => e.name).join()`

func TestBrowserNewIssueShortForm(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("sf", "Short")
		u.project("sg", "Other")
		cur := u.sprint("sf", "Sprint 1", nil)
		u.startSprint(cur.ID)
		u.login()
		u.viewport(1440, 900)
		open := func(path, sel string) {
			u.open(path)
			u.clickUntil(sel, "диалог", `document.querySelector("#dlg-issue").open`)
		}
		open("/activity", "header.top [data-new=issue]")
		if got := u.jsStr(createSeen); got != "title,description,project,type,assignee,priority" {
			u.Errorf("в виду: %s", got)
		}
		if u.seen("#dlg-issue [data-create-reporter]") {
			u.Errorf("автор в форме")
		}
		if got := u.text("#dlg-issue [data-create-more]"); got != "Sprint, estimate, labels and 4 more" {
			u.Errorf("кнопка: %q", got)
		}
		u.js(`document.querySelector("#dlg-issue [data-create-more]").focus()`, nil)
		u.key("Enter")
		u.wait("остальные поля", `document.querySelector("#dlg-issue select[name=sprint]").getClientRects().length > 0`)
		u.key("Escape")

		// What was open stays open for the next form, also after a reload.
		open("/activity", "header.top [data-new=issue]")
		if !u.seen("#dlg-issue select[name=estimate]") {
			u.Errorf("форма забыла, что остальное открыто")
		}
		u.click("#dlg-issue [data-create-more]")
		u.wait("свёрнуто", `!document.querySelector("#dlg-issue select[name=estimate]").getClientRects().length`)
		u.key("Escape")

		// Typed values stay in sight when the rest is folded; a half-typed date is shown, never refused silently.
		open("/activity", "header.top [data-new=issue]")
		u.click("#dlg-issue [data-create-more]")
		u.setValue("#dlg-issue input[name=due]", "2030-01-05")
		u.click("#dlg-issue [data-create-more]")
		if got := u.jsStr(createSeen); got != "title,description,project,type,assignee,priority,due" && got != "title,description,project,type,assignee,due,priority" {
			u.Errorf("a typed date is folded: %s", got)
		}
		u.js(`document.querySelector("#dlg-issue input[name=due]").value = ""`, nil)
		u.click("#dlg-issue [data-create-more]")
		u.js(`document.querySelector("#dlg-issue input[name=due]").focus()`, nil)
		u.key("1")
		u.js(`document.querySelector("#dlg-issue [data-create-more]").click()`, nil)
		u.fill("#dlg-issue input[name=title]", "Half a date")
		u.key("Enter")
		u.wait("the bad date is in sight", `document.querySelector("#dlg-issue").open && document.querySelector("#dlg-issue input[name=due]").getClientRects().length > 0`)
		if got := u.text("#dlg-issue [data-create-more]"); got != "Show fewer fields" {
			u.Errorf("caption: %q", got)
		}
		u.key("Escape")
		u.js(`localStorage.setItem("tb.create.more", "0")`, nil)

		// Filled from the column, so in sight.
		open("/?project=sf", `[data-new=issue][data-status=ready]`)
		if got := u.jsStr(createSeen); got != "title,description,project,type,assignee,status,sprint,priority" {
			u.Errorf("из колонки: %s", got)
		}
		u.fill("#dlg-issue input[name=title]", "From the column")
		u.key("Enter")
		u.wait("создана", `!document.querySelector("#dlg-issue").open`)

		open("/activity", "header.top [data-new=issue]")
		if got := u.jsStr(`document.querySelector("#dlg-issue select[name=project]").value`); got != "sf" {
			u.Errorf("проект по умолчанию: %q", got)
		}
		if got := u.jsStr(createSeen); got != "title,description,project,type,assignee,priority" {
			u.Errorf("заполненное в прошлый раз не должно держать поля: %s", got)
		}
	})
}
