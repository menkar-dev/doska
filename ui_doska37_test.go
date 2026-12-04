//go:build ui

package main

import (
	"regexp"
	"strings"
	"testing"
)

// DOSKA-37: интерфейс по умолчанию английский; переключатель в шапке меняет
// язык шапки, справки по клавишам (строки из JS-каталога) и страницы входа.
func TestBrowserLanguageSwitchDOSKA37(t *testing.T) {
	uiTest(t, func(u *U) {
		cyr := regexp.MustCompile(`[\x{0400}-\x{04FF}]`)
		// Вход: английский по умолчанию, без кириллицы.
		u.open("/login")
		if txt := u.text("main.login"); cyr.MatchString(txt) || !strings.Contains(txt, "Access token") {
			u.Errorf("страница входа по умолчанию: %q", txt)
		}
		u.login()

		u.open("/search")
		if got := u.text("header.top nav"); !strings.Contains(got, "Backlog") || cyr.MatchString(got) {
			u.Errorf("шапка по умолчанию: %q", got)
		}
		if lang := u.jsStr(`document.documentElement.lang`); lang != "en" {
			u.Errorf("lang=%q", lang)
		}
		u.click("[data-keys-help]")
		u.wait("справка", `!!document.querySelector("#keys-help")`)
		if h := u.text("#keys-help"); !strings.Contains(h, "Keyboard shortcuts") || !strings.Contains(h, "Enter or o") || cyr.MatchString(h) {
			u.Errorf("справка en: %q", h)
		}
		u.key("Escape")
		u.wait("справка закрыта", `!document.querySelector("#keys-help")`)

		// На русский: страница остаётся той же, шапка и справка переведены.
		u.nav(func() { u.click("form.lang button") })
		if !strings.HasSuffix(u.url(), "/search") && !strings.Contains(u.url(), "/search") {
			u.Errorf("после смены языка адрес: %s", u.url())
		}
		if got := u.text("header.top nav"); !strings.Contains(got, "Бэклог") {
			u.Errorf("шапка ru: %q", got)
		}
		u.click("[data-keys-help]")
		u.wait("справка ru", `!!document.querySelector("#keys-help")`)
		if h := u.text("#keys-help"); !strings.Contains(h, "Горячие клавиши") || !strings.Contains(h, "Enter или o") {
			u.Errorf("справка ru: %q", h)
		}
		u.key("Escape")

		// Выбор помнится между страницами; назад на английский.
		u.open("/")
		if got := u.text("header.top nav"); !strings.Contains(got, "Доска") {
			u.Errorf("язык не запомнился: %q", got)
		}
		u.nav(func() { u.click("form.lang button") })
		if got := u.text("header.top nav"); !strings.Contains(got, "Board") {
			u.Errorf("обратно на en: %q", got)
		}
	})
}
