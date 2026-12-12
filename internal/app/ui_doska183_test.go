//go:build ui

package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

var sprintBacklogStatuses = []workflow.WStatus{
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

// renamePlace подменяет форму названия места «общий бэклог» (ключи place.backlog[.форма]) до конца теста.
func renamePlace(t *testing.T, en, ru map[string]string) {
	t.Helper()
	for lang, forms := range map[string]map[string]string{"en": en, "ru": ru} {
		for form, v := range forms {
			key := "place.backlog"
			if form != "" {
				key += "." + form
			}
			old, had := i18n.Catalogs[lang][key]
			i18n.Catalogs[lang][key] = v
			t.Cleanup(func() {
				if had {
					i18n.Catalogs[lang][key] = old
				} else {
					delete(i18n.Catalogs[lang], key)
				}
			})
		}
	}
}

// DOSKA-183: правка одного ключа place.backlog меняет название на панели, странице и в подсказках сразу.
func TestBrowserPlaceNameFromOneKeyDOSKA183(t *testing.T) {
	renamePlace(t, map[string]string{"": "Stockpile"}, nil)
	uiTest(t, func(u *U) {
		u.project("pn", "Pn")
		u.task("pn", "Some card", nil)
		u.login()
		u.open("/?project=pn&sprint=")
		u.wait("панель", `document.querySelector('[data-backlog-panel]') !== null`)
		if got := u.text("[data-backlog-panel] .colh-t"); got != "Stockpile" {
			u.Errorf("панель: %q", got)
		}
		if nav := u.text("header.top nav"); !strings.Contains(nav, "Stockpile") || strings.Contains(nav, "Backlog") {
			u.Errorf("меню: %q", nav)
		}
		u.open("/backlog?project=pn")
		if title := u.jsStr(`document.title`); !strings.Contains(title, "Stockpile") {
			u.Errorf("заголовок страницы: %q", title)
		}
	})
}
