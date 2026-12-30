//go:build ui

package web

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

func TestBrowserExtensionFromInstallToOff(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("beta", "Бета")
		no := u.task("beta", "refuse me", map[string]any{"status": "ready"})
		soft := u.task("beta", "warn me", map[string]any{"status": "ready"})
		u.login()

		u.open("/settings/workspace")
		pack := base64.StdEncoding.EncodeToString(extZip(t, "gate", "1.0.0", byTitle))
		u.js(fmt.Sprintf(`(() => { const d = new DataTransfer();
			d.items.add(new File([Uint8Array.from(atob(%q), (c) => c.charCodeAt(0))], "gate.zip"));
			const i = document.querySelector("[data-ext-file]"); i.files = d.files; i.dispatchEvent(new Event("change")); })()`, pack), nil)
		u.wait("что установится", `!!document.querySelector("#ext-dialog[open]")`)
		u.clickJS(`#ext-dialog button.primary`)
		u.wait("расширение в списке", `!!document.querySelector('.ext-row[data-ext="gate"]')`)

		use := func(on bool) {
			u.open("/settings/projects/beta")
			u.clickJS(`.ext-p[data-ext="gate"] [data-ext-use]`)
			u.clickJS(`[data-sec="extensions"] [data-save]`)
			want := `!!document.querySelector('.ext-p[data-ext="gate"] [data-ext-use][data-orig="true"]')`
			if !on {
				want = `!!document.querySelector('.ext-p[data-ext="gate"] [data-ext-use][data-orig="false"]')`
			}
			u.wait("сохранено и перечитано", want)
		}
		move := func(id int64) {
			u.openIssue(id)
			u.js(`void TBIssue.patch({status: "in_progress"}, "ok", "status")`, nil)
		}
		use(true)

		move(no.ID)
		u.wait("окно отказа", `!!document.querySelector("#ack-dialog[data-refused]")`)
		if dlg := u.text("#ack-dialog"); !strings.Contains(dlg, "No pull request <b>") || !strings.Contains(dlg, "Rule gate") {
			u.Errorf("окно отказа: %q", dlg)
		}
		u.clickJS(`#ack-dialog [data-ack-ok]`)
		u.wait("окно закрыто", `!document.querySelector("#ack-dialog")`)
		if st := u.get(no.ID).Status; st != "ready" {
			u.Errorf("после отказа статус %q", st)
		}

		move(soft.ID)
		if dlg := u.ackDialog(); !strings.Contains(dlg, "Tests are running") {
			u.Errorf("окно предупреждения: %q", dlg)
		}
		u.clickJS(`#ack-dialog [data-ack-yes]`)
		u.wait("переведена", fmt.Sprintf(`fetch("/api/v1/issues/%d").then((r) => r.json()).then((t) => t.status === "in_progress")`, soft.ID))

		use(false)
		move(no.ID)
		u.wait("переведена без правила", fmt.Sprintf(`fetch("/api/v1/issues/%d").then((r) => r.json()).then((t) => t.status === "in_progress")`, no.ID))
		u.noDialog("правило выключено")
	})
}
