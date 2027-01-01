//go:build ui

package web

import (
	"testing"
	"time"
)

// say() removes a toast after 2500 ms.
func TestToastSeenAfterExpiry(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		tk := u.task("alpha", "Старое имя", map[string]any{"priority": "P2"})
		u.login()
		u.open("/browse/" + id(tk.ID))

		save := func(name string) {
			u.clickUntil("h1.yt-summary", "заголовок в правке", `document.querySelector("[data-inline-input=title]")`)
			u.js(`document.querySelector("[data-inline-input=title]").select()`, nil)
			u.typeText(name)
			u.key("Enter")
		}
		save("Имя один")
		u.waitToast("Summary saved", false)
		u.wait("тост погас сам", `!document.getElementById("toast").classList.contains("show")`)

		save("Имя два")
		time.Sleep(3 * time.Second)
		u.waitToast("Summary saved", false)
		_, recs, _ := u.toastLog()
		if len(recs) != 2 || u.toastIdx != 2 {
			t.Fatalf("журнал тостов: %+v, съедено %d", recs, u.toastIdx)
		}
	})
}

// The first click does not arrive.
func TestClickUntilRetriesLostClick(t *testing.T) {
	uiTest(t, func(u *U) {
		u.login()
		u.open("/settings/workspace")
		u.js(`window.__clicks = 0; window.addEventListener("click", (e) => {
  if (e.target.closest("[data-new=label]") && ++window.__clicks === 1) e.stopPropagation();
}, true)`, nil)
		u.clickUntil("[data-new=label]", "диалог метки", `document.querySelector("#dlg-label").open`)
		if n := u.jsInt(`window.__clicks`); n != 2 {
			t.Fatalf("щелчков по кнопке %d, ждали 2", n)
		}
	})
}

func TestClickUntilSingleClickWhenOpens(t *testing.T) {
	uiTest(t, func(u *U) {
		u.login()
		u.open("/settings/workspace")
		u.js(`window.__clicks = 0; window.addEventListener("click", (e) => { if (e.target.closest("[data-new=label]")) window.__clicks++; }, true)`, nil)
		u.clickUntil("[data-new=label]", "диалог метки", `document.querySelector("#dlg-label").open`)
		if n := u.jsInt(`window.__clicks`); n != 1 {
			t.Fatalf("щелчков по кнопке %d, ждали 1", n)
		}
	})
}
