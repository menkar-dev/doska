//go:build ui

package main

import (
	"testing"
	"time"
)

// DOSKA-172 (8): общий диалог ввода — фокус в поле, Esc ничего не меняет, Enter отправляет.
func TestBrowserAskDialogDOSKA172(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		sp := u.sprint("alpha", "Старый", nil)
		u.login()
		u.open("/sprints?project=alpha")
		u.manualDialogs()
		btn := `button[data-sprint-rename="` + id(sp.ID) + `"]`

		u.click(btn)
		u.wait("диалог открыт", `document.querySelector("[data-ask]").open`)
		u.wait("фокус в поле", `document.activeElement === document.querySelector("[data-ask] input")`)
		if v := u.jsStr(`document.querySelector("[data-ask] input").value`); v != "Старый" {
			t.Fatalf("поле предзаполнено %q", v)
		}
		u.key("Escape")
		u.wait("диалог закрыт", `!document.querySelector("[data-ask]").open`)
		u.never("запрос после Esc", `document.getElementById("toast").classList.contains("show")`, 600*time.Millisecond)
		if s := u.getSprint(sp.ID); s.Name != "Старый" {
			t.Fatalf("Esc переименовал: %q", s.Name)
		}

		u.click(btn)
		u.wait("диалог открыт", `document.querySelector("[data-ask]").open`)
		u.fill("[data-ask] input", "Новый")
		u.key("Enter")
		u.waitToast("Sprint renamed", false)
		if s := u.getSprint(sp.ID); s.Name != "Новый" {
			t.Fatalf("имя после Enter: %q", s.Name)
		}
	})
}

func sprintNames(u *U) map[string]*Sprint {
	var r struct {
		Sprints []*Sprint `json:"sprints"`
	}
	u.api("GET", "/api/sprints", nil, &r)
	m := map[string]*Sprint{}
	for _, s := range r.Sprints {
		m[s.Name] = s
	}
	return m
}

// DOSKA-172 (1, 2, 7): один диалог «New sprint» на /sprints, при завершении «new», в пикере и в подсказке бэклога.
func TestBrowserSprintDialogEverywhereDOSKA172(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "Задача", map[string]any{"estimate": 2})
		u.login()

		// Бэклог без спринтов: подсказка открывает диалог, имя предзаполнено и обязательно.
		u.open("/backlog?project=alpha")
		u.click("[data-no-sprint-hint] [data-new=sprint]")
		u.wait("диалог", `document.querySelector("#dlg-sprint").open`)
		u.wait("фокус на имени", `document.activeElement === document.querySelector("#dlg-sprint input[name=name]")`)
		if v := u.jsStr(`document.querySelector("#dlg-sprint input[name=name]").value`); v != "Sprint 1" {
			t.Fatalf("имя по умолчанию %q", v)
		}
		u.key("Escape")
		u.wait("закрыт", `!document.querySelector("#dlg-sprint").open`)
		if n := len(sprintNames(u)); n != 0 {
			t.Fatalf("Esc создал спринт: %d", n)
		}
		u.click("[data-no-sprint-hint] [data-new=sprint]")
		u.wait("диалог", `document.querySelector("#dlg-sprint").open`)
		u.fill("#dlg-sprint input[name=name]", "")
		u.key("Enter")
		u.never("создание с пустым именем", `document.getElementById("toast").classList.contains("show")`, 500*time.Millisecond)
		if n := len(sprintNames(u)); n != 0 {
			t.Fatalf("пустое имя создало спринт: %d", n)
		}
		u.fill("#dlg-sprint input[name=name]", "Первый")
		u.key("Enter")
		u.waitToast("Sprint planned", false)
		if sprintNames(u)["Первый"] == nil {
			t.Fatal("спринт не создан")
		}

		// Пикер: «+ New sprint…» создаёт спринт и кладёт в него задачу.
		u.open("/backlog?project=alpha")
		u.click(`button[data-sprint-pick="` + id(tk.ID) + `"]`)
		u.click(".combo .combo-new")
		u.wait("диалог из пикера", `document.querySelector("#dlg-sprint").open`)
		u.fill("#dlg-sprint input[name=name]", "Из пикера")
		u.key("Enter")
		u.wait("задача в новом спринте", `!!document.querySelector('[data-id="`+id(tk.ID)+`"] .sprint-chip, [data-id="`+id(tk.ID)+`"] .sprint-pick')`)
		deadline := time.Now().Add(5 * time.Second)
		for u.get(tk.ID).SprintName != "Из пикера" {
			if time.Now().After(deadline) {
				t.Fatalf("спринт задачи %q", u.get(tk.ID).SprintName)
			}
			time.Sleep(100 * time.Millisecond)
		}

		// Завершение с «new»: диалог с предзаполненным «X (continued)», не создаётся молча.
		sp := sprintNames(u)["Первый"]
		u.task("alpha", "Хвост", map[string]any{"sprint": sp.ID})
		u.startSprint(sp.ID)
		before := len(sprintNames(u))
		u.open("/sprints?project=alpha")
		cf := `form[data-sprint-complete="` + id(sp.ID) + `"] `
		u.setValue(cf+"select[name=move_to]", "new")
		u.click(cf + "button")
		u.wait("диалог продолжения", `document.querySelector("#dlg-sprint").open`)
		if v := u.jsStr(`document.querySelector("#dlg-sprint input[name=name]").value`); v != "Первый (continued)" {
			t.Fatalf("имя продолжения %q", v)
		}
		u.key("Escape")
		u.wait("закрыт", `!document.querySelector("#dlg-sprint").open`)
		if len(sprintNames(u)) != before || u.getSprint(sp.ID).State != "active" {
			t.Fatal("Esc создал спринт или завершил текущий")
		}
		u.click(cf + "button")
		u.wait("диалог продолжения", `document.querySelector("#dlg-sprint").open`)
		u.fill("#dlg-sprint input[name=name]", "Хвост-2")
		u.key("Enter")
		u.waitToast("Sprint completed", false)
		if sprintNames(u)["Хвост-2"] == nil || u.getSprint(sp.ID).State != "closed" {
			t.Fatal("продолжение не создано или спринт не завершён")
		}
	})
}
