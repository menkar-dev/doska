//go:build ui

package web

import (
	"encoding/base32"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/service"
)

func TestBrowserSecondStep(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		u.person("anna")
		dir := shotDir()
		// both widths and themes; the page must fit a phone
		look := func(name, lang string) {
			u.viewport(390, 844)
			if u.jsInt(`document.documentElement.scrollWidth`) > 390 {
				u.Errorf("%s %s: wider than the phone: %d", name, lang, u.jsInt(`document.documentElement.scrollWidth`))
			}
			if dir == "" {
				u.viewport(1440, 900)
				return
			}
			for _, w := range []int{1440, 390} {
				for _, dark := range []bool{false, true} {
					u.dark(dark)
					u.shot(filepath.Join(dir, fmt.Sprintf("%s-%s-%d-%s.png", name, lang, w, map[bool]string{false: "light", true: "dark"}[dark])), w)
				}
			}
			u.dark(false)
			u.viewport(1440, 900)
		}
		for _, lang := range []string{"en", "ru"} {
			u.loginUser("anna", "anna-password-1")
			u.lang(lang)
			u.open("/account")
			look("account", lang)
			u.nav(func() { u.click(`#second-step a`) })
			look("off", lang)
			u.fill(`input[name=password]`, "anna-password-1")
			u.nav(func() { u.click(`main.second form button`) })
			secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(u.text(`code.secret`))
			if err != nil {
				u.Fatalf("secret: %v", err)
			}
			look("setup", lang)
			u.fill(`input[name=code]`, service.TOTPCode(secret, time.Now()))
			u.nav(func() { u.click(`main.second form button`) })
			if u.count(`ul.codes li`) != 10 {
				u.Fatalf("recovery codes: %d", u.count(`ul.codes li`))
			}
			recovery := u.text(`ul.codes li code`)
			look("codes", lang)
			u.nav(func() { u.click(`a.done`) })
			look("on", lang)
			u.nav(func() { u.click(`.second-acts form button`) })

			u.open("/login")
			u.fill(`input[name=username]`, "anna")
			u.fill(`input[name=password]`, "anna-password-1")
			u.nav(func() { u.click(`main.login form button`) })
			look("code", lang)
			u.fill(`input[name=code]`, recovery)
			u.nav(func() { u.click(`main.login form button`) })
			u.wait("signed in", `!location.pathname.startsWith("/login")`)
			u.open("/account")
			u.nav(func() { u.click(`form.logout button`) })

			// the owner resets it from the list of people
			u.login()
			u.lang(lang)
			u.open("/settings/users")
			look("users", lang)
			u.click(`button[data-act="reset-second"]`)
			u.wait("the button is gone", `!document.querySelector('button[data-act="reset-second"]')`)
			u.nav(func() { u.click(`form.logout button`) })
		}
		// required of administrators: the page stands alone
		u.login()
		u.open("/settings/users")
		u.nav(func() { u.click(`#second-step form button`) })
		for _, lang := range []string{"en", "ru"} {
			u.lang(lang)
			u.open("/")
			u.wait("held on the page", `location.pathname === "/account/second-step"`)
			look("forced", lang)
		}
	})
}
