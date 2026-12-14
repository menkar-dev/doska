//go:build ui

package web

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
)

const foldBtn = `button[data-group-fold]`

func (u *U) foldLabel() string { return u.text(foldBtn + " [data-fold-label]") }
func (u *U) collapsedN() int   { return u.count("[data-group].collapsed") }

// Одна кнопка «свернуть/развернуть все»: подпись — следующее действие, «N of M» в смешанном состоянии,
// клавиша Z по e.code, в поле ввода не срабатывает, фокус остаётся на кнопке.
func TestBrowserGroupFoldButtonDOSKA216(t *testing.T) {
	uiTest(t, func(u *U) {
		u.epicFixture()
		u.login()
		u.open("/backlog")
		if u.count(foldBtn) != 0 {
			u.Errorf("без группировки кнопки быть не должно")
		}
		u.open("/backlog?group=epic")
		total := u.count("[data-group]")
		if total < 2 {
			u.Fatalf("групп %d, нужно хотя бы две", total)
		}
		if u.foldLabel() != "Collapse all" || u.jsStr(`document.querySelector('`+foldBtn+`').title`) != "Collapse all groups (Z)" {
			u.Errorf("исходная подпись: %q", u.foldLabel())
		}
		if !u.jsBool(`document.querySelector('[data-fold-state]').textContent === ""`) {
			u.Errorf("«N of M» показано без смешанного состояния")
		}
		if u.jsStr(`document.querySelector('`+foldBtn+`').getAttribute("aria-keyshortcuts")`) != "z" ||
			u.jsInt(`document.querySelector('`+foldBtn+`').getAttribute("aria-controls").split(" ").length`) != total {
			u.Errorf("aria-keyshortcuts/aria-controls")
		}

		// смешанное состояние
		u.click("[data-group] .grp-toggle")
		u.wait("смешанное состояние", `document.querySelector('[data-fold-state]').textContent === "1 of `+fmt.Sprint(total)+` collapsed"`)
		if u.foldLabel() != "Collapse all" || u.jsStr(`document.querySelector('[data-fold-state]').getAttribute("role")`) != "status" {
			u.Errorf("в смешанном состоянии подпись %q", u.foldLabel())
		}

		u.click(foldBtn)
		u.wait("все свёрнуты", fmt.Sprintf(`document.querySelectorAll('[data-group].collapsed').length === %d`, total))
		if u.foldLabel() != "Expand all" || !u.jsBool(`document.querySelector('[data-fold-state]').textContent === ""`) {
			u.Errorf("при всех свёрнутых подпись %q", u.foldLabel())
		}
		if !u.jsBool(`document.activeElement === document.querySelector('` + foldBtn + `')`) {
			u.Errorf("после клика фокус ушёл с кнопки")
		}
		u.click(foldBtn)
		u.wait("все развёрнуты", `document.querySelectorAll('[data-group].collapsed').length === 0 && document.querySelector('`+foldBtn+` [data-fold-label]').textContent === "Collapse all"`)

		// клавиша Z
		u.js(`document.activeElement && document.activeElement.blur()`, nil)
		u.key("z")
		u.wait("Z сворачивает", fmt.Sprintf(`document.querySelectorAll('[data-group].collapsed').length === %d`, total))
		u.key("z")
		u.wait("Z разворачивает", `document.querySelectorAll('[data-group].collapsed').length === 0`)
		u.js(`const i = document.createElement("input"); i.id = "zz"; document.body.append(i); i.focus()`, nil)
		u.key("z")
		u.never("Z в поле ввода", `document.querySelectorAll('[data-group].collapsed').length > 0`, 400*time.Millisecond)
		if u.jsStr(`document.getElementById("zz").value`) != "z" {
			u.Errorf("в поле ввода Z не напечаталась")
		}

		// сохранённое переживает перезагрузку
		u.js(`document.getElementById("zz").remove(); document.activeElement.blur()`, nil)
		u.key("z")
		u.open("/backlog?group=epic")
		u.wait("свёрнуто после перезагрузки", fmt.Sprintf(`document.querySelectorAll('[data-group].collapsed').length === %d && document.querySelector('`+foldBtn+` [data-fold-label]').textContent === "Expand all"`, total))

		// русский
		u.js(`document.cookie = "tb_lang=ru; path=/"`, nil)
		u.open("/backlog?group=epic")
		u.click("[data-group] .grp-toggle")
		u.wait("ru: смешанное", fmt.Sprintf(`document.querySelector('[data-fold-state]').textContent === "свёрнуто %d из %d"`, total-1, total))
		if u.foldLabel() != "Свернуть все" {
			u.Errorf("ru: подпись %q", u.foldLabel())
		}
		u.click(foldBtn)
		u.wait("ru: развернуть", `document.querySelector('`+foldBtn+` [data-fold-label]').textContent === "Развернуть все"`)
		// Z на русской раскладке — та же клавиша: KeyZ
		u.key("z")
		u.wait("ru: Z разворачивает", `document.querySelectorAll('[data-group].collapsed').length === 0`)
	})
}

// Настройка доски «группы по умолчанию»: действует на группы без своего состояния, ручное состояние
// (в том числе явно развёрнутое при умолчании «свёрнуты») запоминается и переживает refresh и перезагрузку.
func TestBrowserGroupDefaultsDOSKA216(t *testing.T) {
	uiTest(t, func(u *U) {
		e1, _, kids := u.epicFixture()
		sp := u.sprint("grp", "Спринт", nil)
		for _, tk := range []*service.TaskDTO{kids[0], kids[1], kids[3]} { // «во втором» остаётся в бэклоге: там тоже две группы
			u.patch(tk.ID, map[string]any{"sprint": sp.Name})
		}
		u.login()
		shot := func(name string) {
			if d := os.Getenv("QA_SHOTS"); d != "" {
				os.MkdirAll(d, 0o755)
				u.shot(filepath.Join(d, name+".png"), 1200)
			}
		}
		pages := []struct{ path, group string }{
			{"/sprints?project=grp&group=epic", fmt.Sprintf(`section.grp[data-group="s%d:e%d"]`, sp.ID, e1.ID)},
			{"/backlog?project=grp&group=epic", `section.grp[data-group]`},
		}

		// по умолчанию развёрнуты
		for _, p := range pages {
			u.open(p.path)
			if u.collapsedN() != 0 {
				u.Errorf("%s: по умолчанию свёрнуто %d", p.path, u.collapsedN())
			}
		}

		// настройка в интерфейсе: селект в /settings
		u.open("/settings/projects/grp")
		u.wait("селект настройки", `document.querySelector('select[data-board-groups]') && document.querySelector('select[data-board-groups]').value === "open"`)
		u.setValue(`select[data-board-groups]`, "shut")
		u.wait("секция помечена", `document.querySelector("#board [data-state]").classList.contains("dirty")`)
		u.click("[data-board-save]")
		u.waitToast("Board setting saved", false)
		var cfg struct {
			ShowBacklog    bool `json:"show_backlog"`
			CollapseGroups bool `json:"collapse_groups"`
		}
		u.api("GET", "/api/projects/grp/board", nil, &cfg)
		if !cfg.CollapseGroups || !cfg.ShowBacklog {
			u.Errorf("настройка не сохранилась: %+v", cfg)
		}

		for pi, p := range pages {
			u.open(p.path)
			total := u.count("[data-group]")
			if u.collapsedN() != total || u.foldLabel() != "Expand all" {
				u.Errorf("%s: при умолчании «свёрнуты» свёрнуто %d из %d, подпись %q", p.path, u.collapsedN(), total, u.foldLabel())
			}
			shot(fmt.Sprintf("216-%d-collapsed-light", pi))
			u.dark(true)
			shot(fmt.Sprintf("216-%d-collapsed-dark", pi))
			u.dark(false)
			// явно развёрнутая группа запоминается и переживает refresh и перезагрузку
			u.click(p.group + " .grp-toggle")
			u.wait("группа развёрнута", `!document.querySelector('`+p.group+`').classList.contains("collapsed")`)
			u.refreshMark()
			u.waitRefreshed("refresh")
			if u.jsBool(`document.querySelector('`+p.group+`').classList.contains("collapsed")`) || u.collapsedN() != total-1 {
				u.Errorf("%s: после refresh развёрнутая группа свернулась или остальные раскрылись (%d свёрнуто)", p.path, u.collapsedN())
			}
			u.open(p.path)
			if u.jsBool(`document.querySelector('`+p.group+`').classList.contains("collapsed")`) || u.collapsedN() != total-1 {
				u.Errorf("%s: после перезагрузки явно развёрнутая группа потеряна", p.path)
			}
			if u.text("[data-fold-state]") != fmt.Sprintf("%d of %d collapsed", total-1, total) {
				u.Errorf("%s: смешанное состояние: %q", p.path, u.text("[data-fold-state]"))
			}
			// «все» тоже запоминается
			u.click(foldBtn) // часть свёрнута -> «Collapse all»
			u.click(foldBtn) // все свёрнуты -> «Expand all»
			u.wait("все развёрнуты", `document.querySelectorAll('[data-group].collapsed').length === 0`)
			u.open(p.path)
			if u.collapsedN() != 0 {
				u.Errorf("%s: «Expand all» не запомнилось при умолчании «свёрнуты»: %d свёрнуто", p.path, u.collapsedN())
			}
		}

		// старый формат ключа: свёрнутые id массивом — читается как раньше при любом умолчании
		u.api("PUT", "/api/projects/grp/board", map[string]any{"collapse_groups": false, "author": "t"}, nil)
		u.open("/backlog?project=grp&group=epic")
		u.js(`localStorage.setItem("tb.groups.backlog", JSON.stringify(["epic/" + document.querySelector("[data-group]").dataset.group])); localStorage.removeItem("tb.groups.backlog.open")`, nil)
		u.open("/backlog?project=grp&group=epic")
		if u.collapsedN() != 1 {
			u.Errorf("прежний ключ tb.groups.*: свёрнуто %d, ждали 1", u.collapsedN())
		}
		shot("216-expanded-default-mixed")
	})
}
