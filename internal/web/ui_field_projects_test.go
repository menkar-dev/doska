//go:build ui

package web

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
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
		u.open("/issue/" + strconv.FormatInt(with.ID, 10))
		u.wait("on the issue of its project", row)
		u.open("/issue/" + strconv.FormatInt(without.ID, 10))
		u.wait("page", `!!document.querySelector(".fr")`)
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

// only with FIELD_SHOTS=<folder>
func TestBrowserFieldProjectShots(t *testing.T) {
	dir := os.Getenv("FIELD_SHOTS")
	if dir == "" {
		t.Skip("FIELD_SHOTS is not set")
	}
	uiTest(t, func(u *U) {
		u.project("alpha", "Demo shop")
		u.project("beta", "Office move")
		u.project("fair", "Winter fair")
		u.project("long", "Preparation of the annual neighbourhood garden festival and market")
		u.project("trip", "Summer trip")
		u.login()
		for _, f := range []map[string]any{
			{"name": "Budget", "type": "number"},
			{"name": "Environment", "type": "select", "options": []map[string]any{{"name": "Production"}, {"name": "Staging"}}, "projects": []string{"alpha"}},
			{"name": "Supplier", "type": "text", "projects": []string{"beta", "fair", "long", "trip", "alpha"}},
			{"name": "Contact", "type": "user", "projects": []string{"long"}},
		} {
			u.api("POST", "/api/v1/fields", f, nil)
		}
		u.task("fair", "Compare the tents", map[string]any{"fields": map[string]any{"cf_supplier": "North hall"}})
		for _, lang := range []string{"en", "ru"} {
			u.lang(lang)
			for name, size := range map[string][2]int{"computer": {1280, 900}, "phone": {390, 844}} {
				u.viewport(size[0], size[1])
				u.open("/settings/workspace#fields")
				u.wait("list", `!!document.querySelector('[data-field="cf_supplier"]')`)
				u.js(`document.getElementById("fields").scrollIntoView()`, nil)
				time.Sleep(300 * time.Millisecond)
				u.snap(filepath.Join(dir, "431-list-"+name+"-"+lang+".png"))
				u.clickUntil(`[data-field="cf_supplier"] [data-field-edit]`, "dialog", `document.getElementById("dlg-field").open`)
				u.click("#dlg-field [name=project][value=fair]")
				time.Sleep(300 * time.Millisecond)
				u.snap(filepath.Join(dir, "431-window-"+name+"-"+lang+".png"))
			}
		}
	})
}
