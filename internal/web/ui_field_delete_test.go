//go:build ui

package web

import (
	"slices"
	"testing"
)

func TestBrowserSettingsFieldDelete(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("alpha", "Demo shop")
		u.login()
		open := `document.getElementById("dlg-field").open`
		create := func(typ, option string) {
			u.clickUntil("[data-field-new]", "dialog", open)
			u.fill("#dlg-field [name=name]", "Platform")
			u.click("#dlg-field [name=scope][value=all]")
			u.setValue("#dlg-field [name=type]", typ)
			u.click("[data-option-add]")
			u.fill("[data-options] li:nth-child(1) input", option)
			u.nav(func() { u.click("#dlg-field button.primary") })
		}
		u.open("/settings/workspace#fields")
		create("select", "Android")
		u.task("alpha", "Coupons at checkout", map[string]any{"fields": map[string]any{"cf_platform": "android"}})
		u.open("/settings/workspace#fields")
		u.wait("a field in use has no delete", `!document.querySelector("[data-field-delete]")`)
		u.nav(func() { u.click(`[data-field="cf_platform"] [data-field-archive]`) })
		u.nav(func() { u.click(`[data-field="cf_platform"] [data-field-delete]`) })
		u.wait("gone", `!document.querySelector('[data-field="cf_platform"]')`)
		want := "confirm: Delete the field “Platform” for good? Its value will be erased in 1 issue. It cannot be brought back."
		if got := u.dialogs(); !slices.Contains(got, want) {
			u.Errorf("asked %q", got)
		}
		create("multiselect", "Web")
		u.wait("again", `!!document.querySelector('[data-field="cf_platform"]:not(.archived)')`)
	})
}
