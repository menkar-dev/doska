//go:build ui

package main

import (
	"strings"
	"testing"
)

// DOSKA-73 (K1): справка «?» перечисляет клавиши, которые слушает код (а не спека §4.5), и AltGr
// не перехватывается. keys_altgr_ignored — синтетические события с AltGraph не открывают окно
// команды и не работают клавишами страницы (j, ?, g).

func TestBrowserKeysHelpListsAll(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.task("alpha", "Первая", nil)
		u.login()
		u.open("/?project=alpha")
		u.click("[data-keys-help]")
		u.wait("справка", `!!document.querySelector("#keys-help")`)
		h := u.text("#keys-help")
		for _, want := range []string{
			"Ctrl+Alt+J", "Ctrl+Alt+K", "Ctrl+Z", "Ctrl+M", "Ctrl+Shift+Backspace", "Ctrl+Enter", "Ctrl+Space",
			"Shift+X", "Delete", "Esc", "Command window", "JQL query field", "Go to",
		} {
			if !strings.Contains(h, want) {
				u.Errorf("в справке нет %q: %q", want, h)
			}
		}
		if got := u.jsStr(`[...document.querySelectorAll("#keys-help kbd")].map((k) => k.textContent).join(",")`); !strings.Contains(got, "Tab") || !strings.Contains(got, "Enter") {
			u.Errorf("клавиши подсказки JQL: %q", got)
		}
		if n := u.jsStr(`String(document.querySelectorAll("#keys-help td.sec").length)`); n != "6" {
			u.Errorf("разделов %s, ждали 6", n)
		}
	})
}

func TestBrowserKeysAltgrIgnored(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Альфа")
		u.task("alpha", "Первая", nil)
		u.login()
		u.open("/?project=alpha")
		u.js("document.activeElement && document.activeElement.blur()", nil)
		// Ctrl+Alt+J как AltGr+J; «?» и «j» без ctrl/alt, но с AltGraph (Linux); «g» тоже.
		res := u.jsStr(`(() => {
			const fire = (init) => { const e = new KeyboardEvent("keydown", Object.assign({ bubbles: true, cancelable: true, modifierAltGraph: true }, init)); document.body.dispatchEvent(e); return e.defaultPrevented; };
			return [
				fire({ code: "KeyJ", key: "j", ctrlKey: true, altKey: true }),
				fire({ code: "KeyJ", key: "j" }),
				fire({ code: "Slash", key: "?", shiftKey: true }),
				fire({ code: "KeyK", key: "k", ctrlKey: true, altKey: true }),
			].join(",");
		})()`)
		if res != "false,false,false,false" {
			u.Errorf("AltGr перехвачен (defaultPrevented): %s", res)
		}
		if u.jsBool(`!!document.getElementById("cmd-root") || !!document.getElementById("keys-help") || !!document.querySelector(".kb-cur")`) {
			u.Errorf("AltGr открыл окно/справку или сдвинул курсор")
		}
		// Контроль: без AltGraph те же клавиши работают.
		u.key("?")
		u.wait("справка по ?", `!!document.getElementById("keys-help")`)
	})
}
