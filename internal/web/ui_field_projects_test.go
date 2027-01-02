//go:build ui

package web

import (
	"testing"
)

func TestBrowserSettingsFieldProjects(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Demo shop")
		u.project("beta", "Office move")
		u.login()
		open := `document.getElementById("dlg-field").open`
		u.open("/settings/workspace#fields")
		u.clickUntil("[data-field-new]", "dialog", open)
		u.fill("#dlg-field [name=name]", "Environment")
		u.click("#dlg-field button.primary")
		u.wait("asked to choose", `!document.querySelector("#dlg-field [data-dialog-err]").hidden`)
		u.click("#dlg-field [name=scope][value=chosen]")
		u.click("#dlg-field button.primary")
		u.wait("asked for a project", `!document.querySelector("#dlg-field [data-dialog-err]").hidden`)
		u.click("#dlg-field [name=project][value=alpha]")
		u.nav(func() { u.click("#dlg-field button.primary") })
		u.wait("the row names the project", `document.querySelector('[data-field="cf_environment"] .where').textContent === "Demo shop"`)

		with := u.task("alpha", "Coupons at checkout", map[string]any{"fields": map[string]any{"cf_environment": "stand"}})
		without := u.task("beta", "Order the desks", nil)
		row := `!!document.querySelector('.fr[data-field="cf_environment"]')`
		u.openIssue(with.ID)
		u.wait("on the issue of its project", row)
		u.openIssue(without.ID)
		u.wait("not in the other project", `!`+row)
		u.open("/search?jql=" + "project%20%3D%20beta")
		u.wait("no column", `!document.querySelector('[data-list-xcol="cf_environment"]')`)
		u.open("/search?jql=" + "project%20%3D%20alpha")
		u.wait("column", `!!document.querySelector('[data-list-xcol="cf_environment"]')`)

		u.open("/settings/workspace#fields")
		u.clickUntil(`[data-field="cf_environment"] [data-field-edit]`, "dialog", open)
		u.wait("its choice", `document.querySelector("#dlg-field [name=scope]:checked").value === "chosen"`)
		u.click("#dlg-field [name=project][value=alpha]")
		u.wait("values are counted", `document.querySelector("#dlg-field [data-kept]").textContent.includes(": 1.")`)
	})
}
