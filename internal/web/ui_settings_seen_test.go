//go:build ui

package web

import (
	"fmt"
	"strings"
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

// Страница участников открыта у одного, а другой тем временем убрал участника или сменил схему.
func TestBrowserMemberSeenDOSKA272(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		mia, noa := u.person("mia"), u.person("noa")
		u.login()
		u.slowRefresh()
		u.role("alpha", mia.ID, "viewer")
		access := func() string {
			return u.jsStr(fmt.Sprintf(`fetch("/api/v1/projects/alpha/access").then((r) => r.json()).then((d) => { const of = (id) => (d.members.find((m) => m.subject === String(id)) || {role: "-"}).role; return of(%d) + "/" + of(%d) + "/" + d.permission_scheme; })`, mia.ID, noa.ID))
		}
		// Секцию перерисовывают уже после ответа: метка на старой разметке пропадает вместе с ней.
		mark := func() { u.js(`document.querySelector("[data-member-add]").dataset.qaOld = "1"`, nil) }
		const reread = `!document.querySelector("[data-qa-old]")`
		const row = `#people tr[data-label="mia"]`
		u.open("/settings/projects/alpha")
		u.role("alpha", mia.ID, "")
		mark()
		u.setValue(row+` [data-member-role]`, "administrator")
		u.wait("список перечитан", reread)
		if got := access(); got != "-/-/0" {
			u.Fatalf("убранный участник вернулся: %s", got)
		}
		u.waitToast("mia was removed", true)
		u.wait("участника нет в списке", `!document.querySelector('`+row+`')`)

		add := func(id int64, role string) {
			mark()
			u.setValue(`[data-member-add] [name=subject]`, fmt.Sprintf("user:%d", id))
			u.setValue(`[data-member-add] [name=role]`, role)
			u.click(`[data-member-add] button`)
			u.wait("список перечитан", reread)
		}
		add(mia.ID, "viewer")
		u.wait("mia в проекте", `!!document.querySelector('`+row+`')`)
		// Две смены подряд, ответа на первую ещё нет: своя же правка — не чужая.
		mark()
		u.js(`for (const v of ["administrator", "developer"]) { const s = document.querySelector('`+row+` [data-member-role]'); s.value = v; s.dispatchEvent(new Event("change", { bubbles: true })); }`, nil)
		u.wait("список перечитан", reread)
		u.wait("роль сменилась", `fetch("/api/v1/projects/alpha/access").then((r) => r.json()).then((d) => d.members.some((m) => m.subject === "`+fmt.Sprint(mia.ID)+`" && m.role === "developer"))`)
		u.role("alpha", noa.ID, "viewer")
		add(noa.ID, "administrator")
		u.waitToast("noa is already", true)
		if got := access(); got != "developer/viewer/0" {
			u.Fatalf("после добавления: %s", got)
		}

		// Страница перечитана целиком: секция новая, роль и «Удалить» по-прежнему работают.
		u.open("/settings/projects/alpha")
		u.js(`TB.refresh().then(() => { document.body.dataset.fresh = "1"; })`, nil)
		u.wait("страница перечитана", `document.body.dataset.fresh === "1"`)
		mark()
		u.setValue(row+` [data-member-role]`, "viewer")
		u.wait("список перечитан", reread)
		if got := access(); got != "viewer/viewer/0" {
			u.Fatalf("роль после обновления страницы: %s", got)
		}
		mark()
		u.setValue(row+` [data-member-role]`, "developer")
		u.wait("список перечитан", reread)

		// Схема проекта.
		u.open("/settings/projects/alpha")
		def := u.jsStr(`fetch("/api/v1/permission-schemes").then((r) => r.json()).then((d) => String(d.items[0].id))`)
		if got := u.send("POST", "/api/v1/permission-schemes", `{"name":"Strict","grants":{"browse":["developer"]}}`); got != "201" {
			u.Fatalf("схема: %s", got)
		}
		strict := u.jsStr(`fetch("/api/v1/permission-schemes").then((r) => r.json()).then((d) => String(d.items.find((s) => s.name === "Strict").id))`)
		if got := u.send("PUT", "/api/v1/projects/alpha/access/scheme", `{"scheme":`+strict+`}`); got != "200" {
			u.Fatalf("схема проекта: %s", got)
		}
		u.setValue(`[data-project-scheme]`, def)
		u.waitToast("Strict", true)
		u.wait("схема на странице", `document.querySelector("[data-project-scheme]").value === "`+strict+`"`)
		if got := access(); got != "developer/viewer/"+strict {
			u.Fatalf("схема проекта затёрта: %s", got)
		}

		// Схема по умолчанию.
		if got := u.send("POST", "/api/v1/permission-schemes", `{"name":"Docs","grants":{"browse":["developer"]}}`); got != "201" {
			u.Fatalf("схема: %s", got)
		}
		u.open("/settings/permissions")
		if got := u.send("PATCH", "/api/v1/permission-schemes/"+strict, `{"is_default":true}`); got != "200" {
			u.Fatalf("схема по умолчанию: %s", got)
		}
		const docs = `[data-scheme-id][data-name="Docs"]`
		u.click(docs + ` summary`)
		u.click(docs + ` [data-do="scheme-default"]`)
		u.waitToast("Strict", true)
		u.wait("страница перечитана", `document.querySelector("[data-scheme-id][data-default]").dataset.name === "Strict"`)
	})
}

// Автообновление при отмеченных галочках: чужой набор подставлен — рядом сказано, что изменилось.
func TestBrowserSetRefreshNoteDOSKA272(t *testing.T) {
	uiTest(t, func(u *U) {
		mia, noa, zed := u.person("mia"), u.person("noa"), u.person("zed")
		u.login()
		u.slowRefresh()
		put := func(ids string) {
			if got := u.send("PATCH", "/api/v1/groups/ops", `{"members":[`+ids+`]}`); got != "200" {
				u.Fatalf("состав: %s", got)
			}
		}
		if got := u.send("POST", "/api/v1/groups", fmt.Sprintf(`{"key":"ops","name":"Ops","members":[%d,%d]}`, mia.ID, noa.ID)); got != "201" {
			u.Fatalf("группа: %s", got)
		}
		u.open("/settings/permissions")
		const form = `[data-group-save="ops"]`
		note := `((document.querySelector('` + form + ` > .conflict') || {}).textContent || "")`
		refresh := func() { u.js(`window.TB.refresh()`, nil) }
		u.click(`[data-group-key="ops"] summary`)
		u.click(fmt.Sprintf(form+` [data-member][value="%d"]`, zed.ID))
		refresh()
		if got := u.jsStr(note); got != "" {
			u.Fatalf("пометка без чужой правки: %s", got)
		}
		put(fmt.Sprint(mia.ID))
		refresh()
		if got := u.jsStr(note); !strings.Contains(got, "removed: noa") || strings.Contains(got, "zed") || strings.Contains(got, "mia") {
			u.Fatalf("пометка: %q", got)
		}
		refresh()
		put("")
		refresh()
		if got := u.jsStr(note); !strings.Contains(got, "removed: mia, noa") {
			u.Fatalf("пометка после второй правки: %q", got)
		}
		// Вернули как было — говорить не о чем.
		put(fmt.Sprintf("%d,%d", mia.ID, noa.ID))
		refresh()
		if got := u.jsStr(note); got != "" {
			u.Fatalf("пометка осталась: %s", got)
		}
		put(fmt.Sprint(mia.ID))
		refresh()
		u.click(form + ` button.primary`)
		u.waitToast("Saved", false)
		if got := u.jsStr(`fetch("/api/v1/groups").then((r) => r.json()).then((d) => d.items[0].members.join(","))`); got != fmt.Sprintf("%d,%d", mia.ID, zed.ID) {
			u.Fatalf("состав после сохранения: %s", got)
		}
		u.wait("пометки нет", `!document.querySelector(".conflict")`)
	})
}
