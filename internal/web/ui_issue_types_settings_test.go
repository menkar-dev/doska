//go:build ui

package web

import "testing"

func TestBrowserTypeSettings(t *testing.T) {
	uiTest(t, func(u *U) {
		u.login()
		for _, lang := range []string{"en", "ru"} {
			typeSettingsIn(u, lang)
		}
	})
}

func typeSettingsIn(u *U, lang string) {
	p, other, plain := "a"+lang, "b"+lang, "c"+lang
	u.project(p, "Alpha "+lang)
	u.project(other, "Beta "+lang)
	u.project(plain, "Plain "+lang)
	u.lang(lang)
	u.api("PUT", "/api/v1/projects/"+plain+"/mode", map[string]any{"mode": "simple"}, nil)

	name := map[string]string{"en": "Spike " + lang, "ru": "Разведка"}[lang]
	const open = `document.getElementById("dlg-type").open`
	row := func(sel string) string { return `[data-types] li[data-name="` + name + `"] ` + sel }
	u.viewport(390, 844)
	u.open("/settings/workspace#types")
	u.clickUntil("[data-type-new]", "dialog", open)
	u.fill("#dlg-type [name=name]", name)
	u.click("#dlg-type [name=icon][value=flask]")
	u.setValue("#dlg-type [name=color]", "#aa5500")
	u.wait("preview", `!!document.querySelector("#dlg-type [data-preview] svg path") && document.querySelector("#dlg-type [data-icons]").style.getPropertyValue("--ti") === "#aa5500"`)
	u.wait("no simple project", `![...document.querySelectorAll("#dlg-type [name=project]")].some((i) => i.value === "`+plain+`")`)
	u.wait("fits the phone", `(() => { const d = document.getElementById("dlg-type"); return d.scrollWidth <= d.clientWidth && d.getBoundingClientRect().right <= innerWidth })()`)
	u.click("#dlg-type [name=project][value=" + p + "]")
	u.nav(func() { u.click("#dlg-type button.primary") })
	u.wait("listed", `!!document.querySelector('`+row("[data-type-edit]")+`')`)
	u.wait("page fits", `document.documentElement.scrollWidth <= innerWidth`)
	key := u.jsStr(`document.querySelector('[data-types] li[data-name="` + name + `"]').dataset.type`)

	// The projects and the name change in the same window.
	u.clickUntil(row("[data-type-edit]"), "dialog", open)
	u.wait("its project is ticked", `document.querySelector("#dlg-type [name=project][value=`+p+`]").checked && document.querySelector("#dlg-type [name=icon][value=flask]").checked`)
	u.click("#dlg-type [name=project][value=" + other + "]")
	u.nav(func() { u.click("#dlg-type button.primary") })
	u.wait("two projects", `document.querySelector('[data-types] li[data-type="`+key+`"]').dataset.projects.includes("`+other+`")`)

	u.click(`[data-types] li[data-type="` + key + `"] [data-type-mv='-1']`)
	u.wait("order saved", `fetch("/api/v1/issue-types").then((r) => r.json()).then((d) => { const k = (d.items || d).map((t) => t.key); return k.indexOf("`+key+`") < k.length - 1 })`)

	u.task(p, "Look first", map[string]any{"type": key})
	// The same address with a hash would not load the page again.
	u.open("/activity")
	u.open("/settings/workspace#types")
	u.wait("count", `document.querySelector('[data-types] li[data-type="`+key+`"]').dataset.usage === "1"`)
	u.nav(func() { u.click(`[data-types] li[data-type="` + key + `"] [data-type-archive]`) })
	u.wait("archived", `!!document.querySelector('[data-types] li[data-type="`+key+`"].archived [data-type-restore]')`)
	u.nav(func() { u.click(`[data-types] li[data-type="` + key + `"] [data-type-restore]`) })
	u.wait("restored", `!!document.querySelector('[data-types] li[data-type="`+key+`"]:not(.archived)')`)

	u.open("/settings/projects/" + p + "#types")
	u.click(`#types [name=type][value=bug]`)
	u.click(`#types [name=type][value=task]`)
	u.wait("default moved off the unticked", `document.querySelector("[data-type-default]").value !== "task"`)
	u.setValue("[data-type-default]", key)
	u.wait("page fits", `document.documentElement.scrollWidth <= innerWidth`)
	u.nav(func() { u.click("[data-types-save]") })
	u.wait("saved", `fetch("/api/v1/projects/`+p+`/issue-types").then((r) => r.json()).then((d) => d.default === "`+key+`" && !d.types.includes("bug") && !d.types.includes("task"))`)

	u.open("/settings/projects/" + plain)
	u.wait("a simple project shows no types", `!document.getElementById("types") && !document.querySelector('a[href="#types"]')`)
}
