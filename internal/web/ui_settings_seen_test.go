//go:build ui

package web

import (
	"fmt"
	"testing"

	"github.com/menkar-dev/doska/internal/workflow"
)

// Форма настроек открыта у одного, а другой сохранил своё: отказ говорит, что изменилось, набранное остаётся,
// повторное сохранение отозванный доступ не возвращает.
func TestBrowserSettingsSeenDOSKA271(t *testing.T) {
	put := func(u *U, method, path, body string) {
		if got := u.send(method, path, body); got != "200" {
			u.Fatalf("%s %s: %s", method, path, got)
		}
	}
	note := func(form, part string) string {
		return fmt.Sprintf(`((document.querySelector(%s) || {}).textContent || "").includes(%s)`, jsq(form+" > .conflict"), jsq(part))
	}
	t.Run("группа", func(t *testing.T) {
		uiTest(t, func(u *U) {
			mia, noa, zed := u.person("mia"), u.person("noa"), u.person("zed")
			u.login()
			u.slowRefresh()
			if got := u.send("POST", "/api/v1/groups", fmt.Sprintf(`{"key":"ops","name":"Ops","members":[%d,%d]}`, mia.ID, noa.ID)); got != "201" {
				u.Fatalf("группа: %s", got)
			}
			u.open("/settings/permissions")
			const form = `[data-group-save="ops"]`
			box := func(id int64) string { return fmt.Sprintf(form+` [data-member][value="%d"]`, id) }
			on := func() string {
				return u.jsStr(`fetch("/api/v1/groups").then((r) => r.json()).then((d) => d.items[0].members.join(","))`)
			}
			u.click(`[data-group-key="ops"] summary`)
			u.click(box(zed.ID))
			put(u, "PATCH", "/api/v1/groups/ops", fmt.Sprintf(`{"members":[%d]}`, mia.ID))
			u.click(form + ` button.primary`)
			u.waitToast("noa", true)
			if got := on(); got != fmt.Sprint(mia.ID) {
				u.Fatalf("отозванный доступ вернулся: %s", got)
			}
			u.wait("пометка", note(form, "noa"))
			u.wait("своё на месте, чужое видно", fmt.Sprintf(`document.querySelector(%s).checked && !document.querySelector(%s).checked`, jsq(box(zed.ID)), jsq(box(noa.ID))))
			u.click(form + ` button.primary`)
			u.waitToast("Saved", false)
			if got := on(); got != fmt.Sprintf("%d,%d", mia.ID, zed.ID) {
				u.Fatalf("после повторного сохранения: %s", got)
			}
			u.wait("пометки нет", `!document.querySelector(".conflict")`)

			// «Отмена» оставляет чужое; своё название не мешает чужому составу.
			u.setValue(form+` input[name=name]`, "Mine")
			put(u, "PATCH", "/api/v1/groups/ops", `{"name":"Theirs"}`)
			u.click(form + ` button.primary`)
			u.waitToast("Theirs", true)
			u.wait("пометка", note(form, "Theirs"))
			u.click(form + ` [data-perm-cancel]`)
			u.wait("чужое название", fmt.Sprintf(`document.querySelector(%s).value === "Theirs" && !document.querySelector(".conflict")`, jsq(form+` input[name=name]`)))
			u.click(`[data-group-key="ops"] summary`)
			u.setValue(form+` input[name=name]`, "Mine")
			put(u, "PATCH", "/api/v1/groups/ops", fmt.Sprintf(`{"members":[%d]}`, mia.ID))
			u.click(form + ` button.primary`)
			u.waitToast("Saved", false)
			if got := on(); got != fmt.Sprint(mia.ID) {
				u.Fatalf("правка названия вернула состав: %s", got)
			}
		})
	})
	t.Run("схема прав", func(t *testing.T) {
		uiTest(t, func(u *U) {
			u.login()
			u.slowRefresh()
			u.open("/settings/permissions")
			const form = `[data-scheme-id][open] form`
			box := func(perm, role string) string { return form + ` [data-grant="` + perm + `"][value="` + role + `"]` }
			id := u.jsStr(`document.querySelector("[data-scheme-id][open]").dataset.schemeId`)
			grants := func() string {
				return u.jsStr(`fetch("/api/v1/permission-schemes").then((r) => r.json()).then((d) => { const g = d.items.find((s) => String(s.id) === ` + jsq(id) + `).grants; return g.edit.join(",") + "/" + g.comment.join(","); })`)
			}
			u.click(box("comment", "viewer"))
			u.js(`fetch("/api/v1/permission-schemes").then((r) => r.json()).then((d) => { const g = d.items.find((s) => String(s.id) === `+jsq(id)+`).grants; g.edit = ["administrator"];
  return fetch("/api/v1/permission-schemes/`+id+`", { method: "PATCH", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ grants: g }) }); }).then((r) => r.status)`, nil)
			u.click(form + ` button.primary`)
			u.waitToast("Developer", true)
			u.wait("пометка", note(form, "Developer"))
			if got := grants(); got != "administrator/administrator,developer" {
				u.Fatalf("отозванное право вернулось: %s", got)
			}
			u.click(form + ` button.primary`)
			u.waitToast("Saved", false)
			if got := grants(); got != "administrator/administrator,developer,viewer" {
				u.Fatalf("после повторного сохранения: %s", got)
			}
		})
	})
	t.Run("процесс", func(t *testing.T) {
		uiTest(t, func(u *U) {
			st := func(key, cat string) workflow.WStatus {
				return workflow.WStatus{Key: key, Label: "St " + key, Color: "#868e96", Category: cat}
			}
			base := []workflow.WStatus{st("idea", "backlog"), st("work", "active"), st("old", "active"), st("end", "done")}
			wid := u.workflow("Flow", base, []workflow.Transition{{From: "idea", To: "work"}})
			path := fmt.Sprintf("/api/v1/workflows/%d", wid)
			other := func(ss []workflow.WStatus, tr ...workflow.Transition) {
				u.api("PUT", path, map[string]any{"name": "Flow", "statuses": ss, "transitions": tr}, nil)
			}
			now := func() string {
				return u.jsStr(`fetch("` + path + `").then((r) => r.json()).then((w) => w.statuses.map((s) => s.key).join(",") + "/" + w.transitions.map((t) => t.from + ">" + t.to).sort().join(","))`)
			}
			const save, sec = `[data-act="save-wf"]`, `#workflows`
			u.login()
			u.slowRefresh()
			u.open(fmt.Sprintf("/settings/workspace?wf=%d", wid))
			u.wait("редактор", `!!document.querySelector('[data-tr="work>end"]')`)
			u.click(`[data-tr="work>end"]`)
			other([]workflow.WStatus{base[0], base[1], st("check", "active"), base[3]}, workflow.Transition{From: "idea", To: "check"})
			u.click(save)
			u.wait("пометка", note(sec, "St check")+" && "+note(sec, "St old"))
			if got := now(); got != "idea,work,check,end/idea>check" {
				u.Fatalf("чужая правка затёрта: %s", got)
			}
			u.wait("своё на месте", `document.querySelector('[data-tr="work>end"]').checked && !document.querySelector('[data-tr="idea>check"]')`)
			// Третий успел ещё раз: повторное сохранение — тоже отказ, уже про новое.
			other([]workflow.WStatus{base[0], base[1], st("check", "active"), base[3]})
			u.click(save)
			u.wait("новая пометка", note(sec, "St idea → St check")+" && !"+note(sec, "St old"))
			u.click(save)
			u.waitToast("saved", false)
			if got := now(); got != "idea,work,old,end/idea>work,work>end" {
				u.Fatalf("после повторного сохранения: %s", got)
			}
			u.wait("пометки нет", `!document.querySelector(".conflict")`)

			// Чужую версию можно взять вместо своей.
			u.click(`[data-tr="old>end"]`)
			other(base)
			u.click(save)
			u.wait("пометка", note(sec, "St work → St end"))
			u.click(`#workflows .conflict button`)
			u.wait("чужая версия", `!document.querySelector(".conflict") && document.querySelectorAll("[data-tr]:checked").length === 0 && document.querySelector('`+save+`').disabled`)
		})
	})
}
