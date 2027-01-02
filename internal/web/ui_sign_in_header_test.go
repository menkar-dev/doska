//go:build ui

package web

import (
	"fmt"
	"path/filepath"
	"testing"
)

// The pages without the layout carry the header of the board and fit a narrow screen.
func TestBrowserSignInHeader(t *testing.T) {
	uiTest(t, func(u *U) {
		u.login()
		u.open("/search")
		const mark = `(() => { const b = document.querySelector("header.top .brand"), r = b.getBoundingClientRect(), s = getComputedStyle(b.closest("header"));
			return [b.innerText, r.left, s.backgroundColor, s.borderBottomColor].join(" ") })()`
		want := map[bool]string{}
		for _, dark := range []bool{false, true} {
			u.dark(dark)
			want[dark] = u.jsStr(mark)
		}
		u.logout()
		for lang, title := range map[string]string{"en": "Log in", "ru": "Вход", "kk": "Кіру"} {
			u.lang(lang)
			u.open("/login?next=/search")
			if got := u.text("main.login h1"); got != title {
				u.Errorf("%s: heading %q", lang, got)
			}
			for _, w := range []int{1440, 390, 320} {
				u.viewport(w, 900)
				for _, dark := range []bool{false, true} {
					u.dark(dark)
					if got := u.jsStr(mark); w == 1440 && got != want[dark] {
						u.Errorf("%s, dark %v: header %q, the board has %q", lang, dark, got, want[dark])
					}
					if over := u.jsInt(`document.documentElement.scrollWidth - innerWidth`); over > 0 {
						u.Errorf("%s, %d px: %d px wider than the screen", lang, w, over)
					}
					if dir := shotDir(); dir != "" && w != 320 {
						u.shot(filepath.Join(dir, fmt.Sprintf("login-%s-%d-%v.png", lang, w, dark)), w)
					}
				}
			}
		}
	})
}
