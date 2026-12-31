//go:build ui

package web

import (
	"strings"
	"testing"
)

// custom fields on the search page: off until chosen in "Columns", then sortable and settable for the selected rows
func TestBrowserCustomListColumns(t *testing.T) {
	uiTest(t, func(u *U) {
		u.project("infra", "Infrastructure")
		long := "A field with a name as long as names get, sixty characters"
		u.api("POST", "/api/v1/fields", map[string]any{"type": "select", "name": "Stage", "options": []map[string]any{{"name": "Alpha"}, {"name": "Beta"}}}, nil)
		u.api("POST", "/api/v1/fields", map[string]any{"type": "text", "name": long, "key": "cf_long"}, nil)
		a := u.task("infra", "First", map[string]any{"fields": map[string]any{"cf_stage": "Beta", "cf_long": strings.Repeat("word ", 100)}})
		u.task("infra", "Second", map[string]any{"fields": map[string]any{"cf_stage": "Alpha"}})
		u.login()
		u.viewport(1440, 900)
		u.open("/search?jql=project%3Dinfra+ORDER+BY+Stage")
		u.wait("hidden by default", `document.querySelector("th[data-col=cf_stage]").hidden && !document.querySelector("th[data-col=cf_stage]").offsetParent`)
		u.click(".yt-cols > summary")
		u.click(`[data-list-xcol=cf_stage]`)
		u.click(`[data-list-xcol=cf_long]`)
		u.wait("the column", `document.querySelector("th[data-col=cf_stage]").offsetParent && document.querySelector("tbody td[data-col=cf_stage]").textContent === "Alpha"`)
		if w := u.jsInt(`document.querySelector("td[data-col=cf_long]").offsetWidth`); w > 300 {
			u.Errorf("a long value takes %d px", w)
		}
		u.open("/search?jql=project%3Dinfra+ORDER+BY+cf_stage+DESC")
		u.wait("the choice stays, sorted", `document.querySelector("th[data-col=cf_stage][aria-sort=descending]").offsetParent && document.querySelector("tbody td[data-col=cf_stage]").textContent === "Beta"`)
		u.click("[data-pick-all]")
		u.click(".bulk-fields > summary")
		u.js(`(() => { const f = document.querySelector("form[data-bulk-fields]");
			f.elements.cf.value = "cf_stage"; f.elements.cf.dispatchEvent(new Event("change", {bubbles: true}));
			f.elements.cf_value.value = "alpha"; f.requestSubmit(); return true; })()`, new(bool))
		u.wait("the question", `document.querySelector("dialog[open]")`)
		u.js(`(() => { document.querySelector("dialog[open] [data-ask-ok]").click(); return true; })()`, new(bool))
		u.wait("changed", `[...document.querySelectorAll("tbody td[data-col=cf_stage]")].every((c) => c.textContent === "Alpha")`)
		if got := string(u.get(a.ID).Fields["cf_stage"].Custom); got != `"alpha"` {
			u.Errorf("stored %s", got)
		}
	})
}
