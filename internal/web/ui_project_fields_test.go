//go:build ui

package web

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

func (u *U) fieldConfig(typ string) (own bool, order []string, rows map[string]screenFieldState) {
	var s struct {
		Own    bool `json:"own"`
		Fields []screenFieldState
	}
	u.api("GET", "/api/v1/field-config?project=demo&type="+typ, nil, &s)
	rows = map[string]screenFieldState{}
	for _, f := range s.Fields {
		order = append(order, f.Key)
		rows[f.Key] = f
	}
	return s.Own, order, rows
}

type screenFieldState struct {
	Key      string `json:"key"`
	OnCreate bool   `json:"on_create"`
	OnView   bool   `json:"on_view"`
	Required bool   `json:"required"`
	Source   string `json:"source"`
}

func fsBox(key, flag string) string {
	return fmt.Sprintf(`.fs-table tr[data-fs="%s"] [data-fs-flag="%s"]`, key, flag)
}

func (u *U) press(sel, key string) {
	u.js(fmt.Sprintf(`document.querySelector(%s).focus()`, jsq(sel)), nil)
	u.key(key)
}

func (u *U) until(desc string, ok func() bool) {
	for end := time.Now().Add(waitTimeout()); !ok(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			u.Fatalf("not reached: %s", desc)
		}
	}
}

func TestBrowserProjectFieldSettings(t *testing.T) {
	uiTest(t, func(u *U) {
		u.screenWorld()
		u.open("/settings/projects/demo#fields")
		u.wait("таблица", `document.querySelectorAll(".fs-table tbody tr").length > 20 && !document.querySelector('.fs-table tr[data-fs="assignee"] input').disabled`)
		u.wait("движок держит своё", `[...document.querySelectorAll('.fs-table tr[data-fs="title"] input')].every((c) => c.checked && c.disabled)`)
		u.wait("причина словами", `document.querySelector('.fs-table tr[data-fs="title"] label').title.length > 10`)

		u.press(fsBox("cf_build", "on_create"), " ")
		u.until("cf_build off the create form", func() bool { _, _, r := u.fieldConfig(""); return !r["cf_build"].OnCreate })
		u.wait("фокус на месте", `document.activeElement === document.querySelector(`+jsq(fsBox("cf_build", "on_create"))+`)`)

		u.js(`const s = document.querySelector("[data-fs-type]"); s.value = "bug"; s.dispatchEvent(new Event("change", {bubbles: true}))`, nil)
		u.wait("у бага всё унаследовано", `!document.querySelector(".fs-table tbody").inert && [...document.querySelectorAll(".fs-table tbody tr")].every((r) => r.classList.contains("inh"))`)
		u.press(fsBox("assignee", "required"), " ")
		u.until("assignee required for bugs", func() bool {
			_, _, r := u.fieldConfig("bug")
			return r["assignee"].Required && r["assignee"].Source == "project+type"
		})
		u.wait("своё видно", `!document.querySelector('.fs-table tr[data-fs="assignee"]').classList.contains("inh") && document.querySelectorAll(".fs-table tr:not(.inh) [data-fs-reset]").length === 1`)
		u.press(`.fs-table tr[data-fs="assignee"] [data-fs-reset]`, "Enter")
		u.until("back to inherited", func() bool { own, _, r := u.fieldConfig("bug"); return !own && !r["assignee"].Required })

		u.press(`.fs-table tr[data-fs="priority"] [data-fs-mv="-1"]`, "Enter")
		u.until("priority moved up", func() bool {
			_, o, _ := u.fieldConfig("bug")
			return slices.Index(o, "priority") < slices.Index(o, "status") && o[len(o)-1] == "watchers"
		})
		u.wait("строки в порядке сервера", `(() => { const k = [...document.querySelectorAll(".fs-table tbody tr")].map((r) => r.dataset.fs); return k.indexOf("priority") < k.indexOf("status") && !document.querySelector("[data-fs-reset-all]").disabled })()`)
		u.press(`[data-fs-reset-all]`, "Enter")
		u.until("all inherited", func() bool { own, _, _ := u.fieldConfig("bug"); return !own })

		for _, dark := range []bool{false, true} {
			u.dark(dark)
			u.viewport(390, 844)
			u.wait("на телефоне без прокрутки вбок", `(() => { const b = document.querySelector("#fields .body"); return b.scrollWidth <= b.clientWidth && document.documentElement.scrollWidth <= innerWidth })()`)
			u.wait("кнопки не наезжают на название и не вылезают", `[...document.querySelectorAll(".fs-table tbody tr")].every((r) => {
				const box = (s) => r.querySelector(s).getBoundingClientRect(), mv = box(".fs-mv"), last = box(".fs-mv button:last-child")
				return last.right <= box("th").left && mv.width >= 2 * last.width && box(".fs-rs button").right <= r.getBoundingClientRect().right + 0.5 })`)
		}
		u.viewport(1280, 900)

		u.api("PUT", "/api/v1/projects/demo/mode", map[string]any{"mode": "simple"}, nil)
		u.press(fsBox("due", "on_view"), " ")
		u.waitToast("simple mode", true)
		u.open("/settings/projects/demo")
		u.wait("у простого проекта раздела нет", `!document.querySelector("#fields") && !document.querySelector('.ps-side a[href="#fields"]')`)
	})
}
