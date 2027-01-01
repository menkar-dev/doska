//go:build ui

package web

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestBrowserSettingsFields(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Alpha")
		u.login()
		u.open("/settings/workspace#fields")
		names := `[...document.querySelectorAll("[data-fields] li[data-field] b")].map((b) => b.textContent).join()`
		rows := func(want string) {
			u.wait("fields "+want, `(`+names+`) === `+jsq(want))
		}
		saveDialog := func() {
			u.nav(func() { u.click("#dlg-field button.primary") })
		}

		u.clickUntil("[data-field-new]", "dialog", `document.getElementById("dlg-field").open`)
		u.fill("#dlg-field [name=name]", "Environment")
		u.click("#dlg-field [name=scope][value=all]")
		u.setValue("#dlg-field [name=type]", "select")
		u.click("[data-option-add]")
		u.fill("[data-options] li:nth-child(1) input", "Production")
		u.key("Enter")
		u.fill("[data-options] li:nth-child(2) input", "Staging")
		saveDialog()
		rows("Environment")

		u.clickUntil("[data-field-new]", "dialog", `document.getElementById("dlg-field").open`)
		u.fill("#dlg-field [name=name]", "Customer")
		u.wait("the box stands before its label", `(() => { const b = document.querySelector("#dlg-field [name=multiline]").getBoundingClientRect(), l = document.querySelector("#dlg-field [name=multiline]").parentElement.getBoundingClientRect(); return b.left - l.left < 12 && l.height < 44; })()`)
		u.click("#dlg-field [name=scope][value=all]")
		saveDialog()
		rows("Environment,Customer")

		issue := u.task("alpha", "Coupons at checkout", nil)
		u.patch(issue.ID, map[string]any{"fields": map[string]any{"cf_environment": "Staging"}})

		u.open("/settings/workspace")
		u.wait("count", `document.querySelector('[data-field="cf_environment"] .n').textContent === "Issues: 1"`)

		// Rename; an option held by an issue cannot be removed.
		u.clickUntil(`[data-field="cf_environment"] [data-field-edit]`, "dialog", `document.getElementById("dlg-field").open`)
		u.click("[data-options] li:nth-child(2) [data-option-del]")
		u.click("#dlg-field button.primary")
		u.wait("refusal", `!document.querySelector("#dlg-field [data-dialog-err]").hidden`)
		u.click("#dlg-field [data-dialog-close]")
		u.clickUntil(`[data-field="cf_environment"] [data-field-edit]`, "dialog", `document.getElementById("dlg-field").open`)
		u.fill("#dlg-field [name=name]", "Server")
		u.click("[data-options] li:nth-child(2) [data-option-mv='-1']")
		saveDialog()
		rows("Server,Customer")
		if got := u.text(`[data-field="cf_environment"] .t`); !strings.Contains(got, "Staging, Production") {
			u.Errorf("options: %q", got)
		}

		u.click(`[data-field="cf_customer"] [data-field-mv='-1']`)
		rows("Customer,Server")
		u.wait("order saved", `fetch("/api/v1/fields").then((r) => r.json()).then((d) => (d.items || d).filter((f) => f.key).map((f) => f.key + f.pos).sort().join() === "cf_customer1,cf_environment2")`)

		u.nav(func() { u.click(`[data-field="cf_environment"] [data-field-archive]`) })
		u.wait("archived", `!!document.querySelector('[data-field="cf_environment"].archived [data-field-restore]')`)
		u.nav(func() { u.click(`[data-field="cf_environment"] [data-field-restore]`) })
		u.wait("restored", `!!document.querySelector('[data-field="cf_environment"]:not(.archived)')`)

		// Someone else renames the field while the window is open: nothing is overwritten unseen.
		u.open("/settings/workspace")
		u.clickUntil(`[data-field="cf_environment"] [data-field-edit]`, "dialog", `document.getElementById("dlg-field").open`)
		u.api("PATCH", "/api/v1/fields/cf_environment", map[string]any{"name": "Stand"}, nil)
		u.fill("#dlg-field [name=name]", "Machine")
		u.click("#dlg-field button.primary")
		u.wait("changed meanwhile", `!document.querySelector("#dlg-field [data-dialog-err]").hidden`)
		if got := u.jsStr(`document.querySelector("#dlg-field [name=name]").value`); got != "Machine" {
			u.Errorf("typed name: %q", got)
		}
		saveDialog()
		rows("Customer,Machine")

		u.viewport(360, 800)
		wide := `(() => { const b = document.querySelector("#fields > .body"), d = document.getElementById("dlg-field");
			return Math.max(document.documentElement.scrollWidth - 360, b.scrollWidth - b.clientWidth, d.open ? d.scrollWidth - d.clientWidth : 0); })()`
		if got := u.jsInt(wide); got > 0 {
			u.Errorf("phone: the list is %d px too wide", got)
		}
		u.clickUntil(`[data-field="cf_environment"] [data-field-edit]`, "dialog", `document.getElementById("dlg-field").open`)
		if got := u.jsInt(wide); got > 0 {
			u.Errorf("phone: the window is %d px too wide", got)
		}
	})
}

// Invented data for the pictures.
func TestBrowserSettingsFieldsPictures(t *testing.T) {
	uiTest(t, func(u *U) {
		dir := shotDir()
		if dir == "" {
			t.Skip("UI_SHOTS is not set")
		}
		u.project("shop", "Shop")
		u.login()
		for _, body := range []string{
			`{"name":"Environment","type":"select","options":[{"name":"Production"},{"name":"Staging"},{"name":"Local"}]}`,
			`{"name":"Platforms","type":"multiselect","options":[{"name":"Web"},{"name":"Android"},{"name":"iOS"}]}`,
			`{"name":"Customer","type":"text"}`,
			`{"name":"Budget","type":"number","min":0,"max":5000}`,
			`{"name":"Reviewer","type":"user"}`,
			`{"name":"Old tracker link","type":"link"}`,
		} {
			u.send("POST", "/api/v1/fields", body)
		}
		for i, title := range []string{"Coupons at checkout", "Receipts by mail", "Search by size"} {
			issue := u.task("shop", title, nil)
			u.patch(issue.ID, map[string]any{"fields": map[string]any{"cf_environment": "Staging"}})
			if i == 0 {
				u.patch(issue.ID, map[string]any{"fields": map[string]any{"cf_customer": "North Store"}})
			}
		}
		u.send("DELETE", "/api/v1/fields/cf_old_tracker_link", "")
		u.open("/settings/workspace#fields")
		cut := `document.querySelectorAll(".ps-sec:not(#fields)").forEach((s) => { s.hidden = true; })`
		u.js(cut, nil)
		u.shot(filepath.Join(dir, "101-fields-computer.png"), 1200)
		u.shot(filepath.Join(dir, "101-fields-phone.png"), 390)
	})
}
