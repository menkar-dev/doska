//go:build ui

package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Мастер импорта переживает автообновление на каждом шаге, а фокус при переходе остаётся в шаге.
func TestBrowserImportWizardDOSKA309(t *testing.T) {
	uiTest(t, func(u *U) {
		csv := filepath.Join(t.TempDir(), "issues.csv")
		if err := os.WriteFile(csv, []byte("Summary,Issue key,Status,Extra\nFirst,ZED-1,To Do,\nSecond,ZED-2,Done,\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		step := func(n string) string { return `!document.querySelector('[data-step="` + n + `"]').hidden` }
		ready := `!document.querySelector('[data-act="next"]').disabled`
		inStep := func(n string) {
			if !u.jsBool(`document.querySelector('[data-step="` + n + `"]').contains(document.activeElement)`) {
				t.Errorf("шаг %s: фокус вне шага", n)
			}
			u.js(`document.activeElement.blur()`, nil)
			time.Sleep(3 * refreshWait())
			if !u.jsBool(step(n)) {
				t.Fatalf("автообновление стёрло шаг %s", n)
			}
			if u.jsBool(`!!document.querySelector("#stale:not([hidden])")`) {
				t.Errorf("шаг %s: предложено обновить страницу, которой нечего перечитывать", n)
			}
		}
		u.login()
		u.open("/settings/import")
		u.attach(`[name="file"]`, csv)
		u.wait("файл прочитан", `!document.querySelector("[data-recognised]").hidden`)
		u.fill(`[name="name"]`, "Магазин")
		u.wait("подсказка о ключе", `document.querySelector("[data-key-why]").textContent !== ""`)
		u.fill(`[name="key"]`, "zed")
		u.wait("дальше можно", ready)
		if s := u.text("[data-key-why]"); s != "" {
			t.Errorf("ключ введён, а подсказка осталась: %s", s)
		}
		u.click(`[data-act="next"]`)
		u.wait("шаг 2", step("2"))
		if s := u.text(`[data-step="2"] summary`); !strings.Contains(s, "1 empty column") {
			t.Errorf("пустые колонки не свёрнуты: %q", s)
		}
		inStep("2")
		u.wait("всё сопоставлено", ready)
		u.click(`[data-act="next"]`)
		u.wait("шаг 3", step("3"))
		inStep("3")
		u.click(`[data-act="next"]`)
		u.wait("шаг 4", step("4"))
		inStep("4")
		if s := u.text(`[data-step="4"]`); !strings.Contains(s, "Imported 2") {
			t.Errorf("итог: %s", s)
		}
	})
}
