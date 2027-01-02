//go:build ui

package web

import (
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// UI_SHOTS=<directory>
func TestBrowserPlanNewSprintAsksNameGoal(t *testing.T) {
	uiTest(t, func(u *U) {
		f := store.DoskaFlow()
		wf := u.workflow(f.Name, f.Statuses, f.Transitions)
		u.projectWithWorkflow("alpha", "Alpha", wf)
		u.task("alpha", "Backlog one", map[string]any{"estimate": 3})
		u.login()
		u.viewport(1440, 900)
		list := func() []store.Sprint {
			var r struct {
				Sprints []store.Sprint `json:"items"`
			}
			u.api("GET", "/api/sprints", nil, &r)
			return r.Sprints
		}
		count := func() int { return len(list()) }
		u.open("/sprints/plan")
		u.wait("планировщик", `!!document.querySelector("[data-plan-new]")`)
		before := count()
		u.click("[data-plan-new]")
		u.wait("форма", `!!document.querySelector("dialog[open] input[name=name]")`)
		if n := count(); n != before {
			u.Errorf("спринт создан до отправки формы: %d -> %d", before, n)
		}
		u.key("Escape")
		u.wait("диалог закрыт", `!document.querySelector("dialog[open]")`)
		if n := count(); n != before {
			u.Errorf("Esc создал спринт: %d -> %d", before, n)
		}
		u.click("[data-plan-new]")
		u.waitFor("форма снова", `!!document.querySelector("dialog[open] input[name=name]")`, waitTimeout())
		if !u.jsBool(`document.querySelector("dialog[open] input[name=name]").value === "Sprint 1"`) {
			u.Errorf("название по умолчанию не «Sprint 1»")
		}
		u.click("dialog[open] [data-dialog-close]")
		u.wait("диалог закрыт кнопкой", `!document.querySelector("dialog[open]")`)
		if n := count(); n != before {
			u.Errorf("Cancel создал спринт: %d -> %d", before, n)
		}
		u.click("[data-plan-new]")
		u.waitFor("форма в третий раз", `!!document.querySelector("dialog[open] input[name=name]")`, waitTimeout())
		if !u.jsBool(`document.activeElement.name === "name" && document.activeElement.selectionStart === 0 && document.activeElement.selectionEnd === document.activeElement.value.length`) {
			u.Errorf("фокус не на названии с выделенным текстом")
		}
		u.fill(`dialog[open] input[name=name]`, "Release 9")
		u.fill(`dialog[open] textarea[name=goal]`, "Ship the thing")
		u.click("dialog[open] input[name=name]")
		u.key("Enter")
		u.wait("переход на новый спринт", `location.search.includes("sprint=")`)
		l := list()
		found := false
		for _, s := range l {
			if s.Name == "Release 9" && s.Goal == "Ship the thing" {
				found = true
			}
		}
		if !found {
			u.Errorf("спринт с введённым названием и целью не найден: %+v", l)
		}
	})
}
