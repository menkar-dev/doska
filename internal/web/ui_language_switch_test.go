//go:build ui

package web

import (
	"regexp"
	"strings"
	"testing"
)

func TestBrowserLanguageSwitch(t *testing.T) {
	uiTest(t, func(u *U) {
		cyr := regexp.MustCompile(`[\x{0400}-\x{04FF}]`)
		u.open("/login")
		if txt := u.text("main.login"); cyr.MatchString(txt) || !strings.Contains(txt, "Username") {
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
		u.click("header.top .hbtn[data-keys-help]")
		u.wait("справка", `!!document.querySelector("#keys-help")`)
		if h := u.text("#keys-help"); !strings.Contains(h, "Keyboard shortcuts") || !strings.Contains(h, "Enter or o") || cyr.MatchString(h) {
			u.Errorf("справка en: %q", h)
		}
		u.key("Escape")
		u.wait("справка закрыта", `!document.querySelector("#keys-help")`)

		u.pickLang("ru")
		if !strings.HasSuffix(u.url(), "/search") && !strings.Contains(u.url(), "/search") {
			u.Errorf("после смены языка адрес: %s", u.url())
		}
		if got := u.text("header.top nav"); !strings.Contains(got, "Бэклог") {
			u.Errorf("шапка ru: %q", got)
		}
		u.click("header.top .hbtn[data-keys-help]")
		u.wait("справка ru", `!!document.querySelector("#keys-help")`)
		if h := u.text("#keys-help"); !strings.Contains(h, "Горячие клавиши") || !strings.Contains(h, "Enter или o") {
			u.Errorf("справка ru: %q", h)
		}
		u.key("Escape")

		u.open("/")
		if got := u.text("header.top nav"); !strings.Contains(got, "Доска") {
			u.Errorf("язык не запомнился: %q", got)
		}
		u.pickLang("en")
		if got := u.text("header.top nav"); !strings.Contains(got, "Board") {
			u.Errorf("обратно на en: %q", got)
		}

		u.pickLang("kk")
		if got := u.text("header.top nav"); !strings.Contains(got, "Тақта") || u.count(`header.top .hlang button[value="kk"][aria-current]`) != 1 {
			u.Errorf("kk: %q", got)
		}
		u.viewport(390, 844)
		u.click("header.top details.me summary")
		u.nav(func() { u.click(`header.top form.lang button[value="ru"]`) })
		if lang := u.jsStr(`document.documentElement.lang`); lang != "ru" {
			u.Errorf("on a phone: %q", lang)
		}
		u.logout()
		u.open("/login")
		if n := u.count("main.login form.lang button"); n != 2 {
			u.Errorf("languages to switch to on the sign-in page: %d", n)
		}
		u.nav(func() { u.click(`main.login form.lang button[value="kk"]`) })
		if lang := u.jsStr(`document.documentElement.lang`); lang != "kk" {
			u.Errorf("on the sign-in page: %q", lang)
		}
	})
}
