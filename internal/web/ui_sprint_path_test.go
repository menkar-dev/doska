//go:build ui

package web

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestBrowserSprintPath(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		first, second := u.sprint("alpha", "First", nil), u.sprint("alpha", "Second", nil)
		u.sprint("alpha", "Third", nil)
		task := u.task("alpha", "Moves along", map[string]any{"sprint": "First", "estimate": 3})
		for _, sp := range []struct {
			id   int64
			next string
		}{{first.ID, "Second"}, {second.ID, "Third"}} {
			u.startSprint(sp.id)
			u.api("POST", fmt.Sprintf("/api/sprints/%d/complete", sp.id), map[string]any{"move_to": sp.next, "author": "test"}, nil)
		}
		u.sprint("alpha", "Fourth", nil)
		u.login()
		u.open(fmt.Sprintf("/browse/%d", task.ID))
		rows := `[...document.querySelectorAll('[data-field="sprints"] [data-sprint-past]')].map((r) => r.textContent.trim().replace(/\s+/g, " ")).join("|")`
		if got, want := u.jsStr(rows), "First carried over|Second carried over|Third planned"; got != want {
			u.Errorf("спринты: %q, ждали %q", got, want)
		}
		line := `document.querySelector('[data-field="sprints"] summary').textContent.trim().replace(/\s+/g, " ")`
		if got, want := u.jsStr(line), "Third planned carried over 2 times"; got != want {
			u.Errorf("folded sprints: %q, want %q", got, want)
		}
		if u.jsBool(`document.querySelector('[data-field="sprints"] [data-sprint-past]').checkVisibility()`) {
			u.Errorf("the sprints are not folded")
		}
		if dir := shotDir(); dir != "" {
			u.shot(filepath.Join(dir, "431-sprints-folded.png"), 1200)
		}
		u.click(`[data-field="sprints"] summary`)
		u.click(`.yt-fields .fr[data-field="sprint"] .k`)
		u.click(`.yt-pop .opt[data-label="Fourth"]`)
		u.wait("последняя строка сменилась", rows+` === "First carried over|Second carried over|Fourth planned"`)
		if dir := shotDir(); dir != "" {
			u.shot(filepath.Join(dir, "182-issue.png"), 1200)
			u.shot(filepath.Join(dir, "182-issue-360.png"), 360)
			u.open("/reports?sprint=" + fmt.Sprint(first.ID))
			u.shot(filepath.Join(dir, "158-reports.png"), 1200)
			u.open(fmt.Sprintf("/browse/%d", task.ID))
		}
		u.viewport(360, 800)
		if u.jsBool(`document.documentElement.scrollWidth > screen.width`) {
			u.Errorf("карточка шире телефона")
		}
		u.nav(func() { u.click(fmt.Sprintf(`[data-sprint-past="%d"] a`, first.ID)) })
		u.wait("страница закрытого спринта", `location.pathname === "/sprints/`+fmt.Sprint(first.ID)+`"`)
	})
}
