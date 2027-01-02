//go:build ui

package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Screenshots with IMPORT_SHOTS.
func TestBrowserImportContent(t *testing.T) {
	shots := os.Getenv("IMPORT_SHOTS")
	for _, lang := range []string{"en", "ru"} {
		uiTest(t, func(u *U) {
			csv := filepath.Join(t.TempDir(), "issues.csv")
			head := "Summary,Issue key,Issue id,Issue Type,Status,Description,Comment,Outward issue link (Blocks),Outward issue link (Cloners),Fix Version/s,Sprint,Attachment\n"
			rows := "Checkout page,ZED-1,1,Story,To Do,\"h2. Goal\n||Step||Owner||\n|pay|ann|\",02/Jan/26 10:00;ann;Looks *good*,ZED-2,ZED-2,1.0,Sprint 4,03/Jan/26 10:00;ann;mock.png;https://example.org/mock.png\n" +
				"Payment form,ZED-2,2,Task,Done,Short,,ZED-9,,1.0,,\n"
			if err := os.WriteFile(csv, []byte(head+rows), 0o600); err != nil {
				t.Fatal(err)
			}
			w := 1280
			if lang == "ru" {
				w = 390
			}
			shot := func(name string) {
				if shots == "" {
					return
				}
				os.MkdirAll(shots, 0o755)
				u.shot(filepath.Join(shots, name+"-"+lang+".png"), w)
			}
			step := func(n string) string { return `!document.querySelector('[data-step="` + n + `"]').hidden` }
			ready := `!document.querySelector('[data-act="next"]').disabled`
			u.login()
			u.js(`document.cookie = "`+langCookie+`=`+lang+`; path=/"`, nil)
			u.viewport(w, 900)
			u.open("/settings/import")
			u.attach(`[name="file"]`, csv)
			u.wait("файл прочитан", `!document.querySelector("[data-recognised]").hidden`)
			u.fill(`[name="name"]`, "Shop")
			u.wait("дальше можно", ready)
			u.click(`[data-act="next"]`)
			u.wait("шаг 2", step("2"))
			if !u.jsBool(`document.querySelector('[name="textformat"]').value === "jira"`) {
				t.Error("формат текста не предложен по источнику")
			}
			if !u.jsBool(`!!document.querySelector('[name="sprintlabel"]') && !document.querySelector('[name="sprintlabel"]').checked`) {
				t.Error("спринт по умолчанию не метка")
			}
			if s := u.text(`[data-step="2"]`); !strings.Contains(s, "Cloners") {
				t.Error("нет выбора для прочего типа связи")
			}
			shot("2-mapping")
			u.wait("всё сопоставлено", ready)
			u.click(`[data-act="next"]`)
			u.wait("шаг 3", step("3"))
			shot("3-preview")
			want := "Comments 1 · Links 2 · Versions 1 (new 1) · Attachments left behind 1"
			if lang == "ru" {
				want = "Комментарии 1 · Связи 2 · Версии 1 (новых 1) · Вложений не перенесено 1"
			}
			if s := u.text("[data-step=\"3\"] [data-extras]"); s != want {
				t.Errorf("предпросмотр: %q", s)
			}
			u.click(`[data-act="next"]`)
			u.wait("шаг 4", step("4"))
			shot("4-result")
			if s := u.text("[data-step=\"4\"] [data-extras]"); s != want {
				t.Errorf("итог: %q", s)
			}
			u.open("/browse/ZED-1")
			shot("5-issue")
			page := u.text("main")
			for _, s := range []string{"Goal", "Looks good"} {
				if !strings.Contains(page, s) {
					t.Errorf("на странице задачи нет %q", s)
				}
			}
			if !u.jsBool(`[...document.querySelectorAll("main table tr")].some(r =>
				[...r.querySelectorAll("td")].map(c => c.textContent.trim()).join("|") === "pay|ann")`) {
				t.Error("таблица из Jira не показана таблицей")
			}
		})
	}
}
