//go:build ui

package main

import (
	"os"
	"testing"
)

// DOSKA-159: «New sprint» в планировщике должен спросить название и цель до
// создания спринта. Сейчас plan.js шлёт POST /api/sprints с одним author —
// спринт создаётся сразу, с названием по умолчанию и пустой целью.
// Снимки: DOSKA159_SHOTS=<каталог>.
func TestBrowserPlanNewSprintAsksNameGoalDOSKA159(t *testing.T) {
	uiTest(t, func(u *U) {
		f := doskaFlow()
		wf := u.workflow(f.Name, f.Statuses, f.Transitions)
		u.projectWithWorkflow("alpha", "Alpha", wf)
		u.task("alpha", "Backlog one", map[string]any{"estimate": 3})
		u.login()
		u.viewport(1440, 900)
		shots := os.Getenv("DOSKA159_SHOTS")
		shot := func(n string) {
			if shots != "" {
				u.shot(shots+"/"+n+".png", 1440)
			}
		}
		list := func() []Sprint {
			var r struct {
				Sprints []Sprint `json:"sprints"`
			}
			u.api("GET", "/api/sprints", nil, &r)
			return r.Sprints
		}
		count := func() int { return len(list()) }
		u.open("/sprints/plan")
		u.wait("планировщик", `!!document.querySelector("[data-plan-new]")`)
		shot("1-planner-before")
		before := count()
		u.click("[data-plan-new]")
		// Ждём либо поле названия (диалог/форма), либо уход на созданный спринт.
		u.waitFor("форма или переход", `!!document.querySelector("dialog[open] input[name=name]") || location.search.includes("sprint=")`, waitTimeout())
		shot("2-after-new-sprint")
		if !u.jsBool(`!!document.querySelector("dialog[open] input[name=name]")`) {
			l := list()
			u.Errorf("нет формы названия/цели; спринт создан сразу (было %d, стало %d): %+v", before, len(l), l)
			// Сравнение: форма на /sprints спрашивает название и цель.
			u.open("/sprints")
			u.wait("форма на /sprints", `!!document.querySelector("form[data-sprint-create] textarea[name=goal]")`)
			shot("3-sprints-page-create-form")
			return
		}
		if n := count(); n != before {
			u.Errorf("спринт создан до отправки формы: %d -> %d", before, n)
		}
		// Esc — отмена: ничего не создаётся, диалог закрыт.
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
		u.click("dialog[open] [data-plan-newcancel]")
		u.wait("диалог закрыт кнопкой", `!document.querySelector("dialog[open]")`)
		if n := count(); n != before {
			u.Errorf("Cancel создал спринт: %d -> %d", before, n)
		}
		u.click("[data-plan-new]")
		u.waitFor("форма в третий раз", `!!document.querySelector("dialog[open] input[name=name]")`, waitTimeout())
		shot("2b-form-open")
		if !u.jsBool(`document.activeElement.name === "name" && document.activeElement.selectionStart === 0 && document.activeElement.selectionEnd === document.activeElement.value.length`) {
			u.Errorf("фокус не на названии с выделенным текстом")
		}
		u.dark(true)
		shot("2c-form-dark")
		u.dark(false)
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
