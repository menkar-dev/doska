//go:build ui

package main

import (
	"fmt"
	"testing"
)

var sprintBacklogStatuses = []WStatus{
	{Key: "todo", Label: "Sprint backlog", Category: "backlog", Color: "#868e96"},
	{Key: "doing", Label: "In Progress", Category: "active", Color: "#3b5bdb"},
	{Key: "done", Label: "Done", Category: "done", Color: "#2b8a3e"},
}

// DOSKA-183: общий бэклог — без задач открытого спринта и под именем «Backlog»/«Бэклог», а не статуса.
func TestBrowserSharedBacklogExcludesSprintDOSKA183(t *testing.T) {
	uiTest(t, func(u *U) {
		wf := u.workflow("Свой", sprintBacklogStatuses, nil)
		u.projectWithWorkflow("bk", "Bk", wf)
		sp := u.sprint("bk", "Sprint 1", nil)
		u.startSprint(sp.ID)
		free := u.task("bk", "Free card", nil)
		taken := u.task("bk", "Taken card", map[string]any{"sprint": sp.ID})
		if tk := u.get(taken.ID); tk.Category != "backlog" || tk.SprintName != "Sprint 1" {
			u.Fatalf("предпосылка: задача спринта должна быть категории backlog: %+v", tk)
		}
		u.login()
		u.viewport(1440, 900)

		panel := `[data-backlog-panel]`
		has := func(sel string, id int64) bool {
			return u.jsBool(fmt.Sprintf(`document.querySelector('%s .yt-bl-row[data-id="%d"]') !== null`, sel, id))
		}
		for _, lang := range []string{"en", "ru"} {
			title := "Backlog"
			if lang == "ru" {
				u.open("/")
				u.nav(func() { u.click("form.lang button") })
				title = "Бэклог"
			}
			u.open("/?project=bk&sprint=")
			u.wait(lang+": панель", `document.querySelector('`+panel+`') !== null`)
			if got := u.text(panel + " .colh-t"); got != title {
				u.Errorf("%s: заголовок панели %q, want %q", lang, got, title)
			}
			if !has(panel, free.ID) || has(panel, taken.ID) {
				u.Errorf("%s: панель: свободная=%v, взятая в спринт=%v", lang, has(panel, free.ID), has(panel, taken.ID))
			}
			u.open("/backlog?project=bk")
			if u.count(`a[href$="/browse/`+free.Key+`"]`) == 0 || u.count(`a[href$="/browse/`+taken.Key+`"]`) != 0 {
				u.Errorf("%s: страница бэклога: свободная %d, взятая %d", lang, u.count(`a[href$="/browse/`+free.Key+`"]`), u.count(`a[href$="/browse/`+taken.Key+`"]`))
			}
		}
	})
}
