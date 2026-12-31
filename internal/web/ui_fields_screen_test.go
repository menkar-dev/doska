//go:build ui

package web

// Every name and value here is made up.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

type screenWorld struct{ id int64 }

// a project with one field of every type, all on both screens
func (u *U) screenWorld() screenWorld {
	u.project("demo", "Demo shop")
	mia, err := u.st.CreateUser(context.Background(), store.UserInput{Username: "mia", Name: "Mia Stone", Password: "mia-password-1"})
	if err != nil {
		u.Fatalf("user: %v", err)
	}
	u.login()
	if got := u.send("PUT", "/api/v1/projects/demo/access/members", fmt.Sprintf(`{"subject_kind":"user","subject":"%d","role":"developer"}`, mia.ID)); got != "200" {
		u.Fatalf("role: %s", got)
	}
	on := []any{}
	for _, d := range []map[string]any{
		{"name": "Environment", "type": "select", "options": []map[string]any{{"name": "Production", "color": "#c0362c"}, {"name": "Staging", "color": "#0ca678"}}},
		{"name": "Areas", "type": "multiselect", "options": []map[string]any{{"name": "Checkout"}, {"name": "Catalogue"}, {"name": "Delivery"}}},
		{"name": "Build", "type": "text"},
		{"name": "Customers hit", "type": "number"},
		{"name": "Seen on", "type": "date"},
		{"name": "Tester", "type": "user"},
		{"name": "Report", "type": "link"},
		{"name": "Steps to reproduce", "type": "text", "multiline": true},
	} {
		var f struct {
			Key string `json:"key"`
		}
		u.api("POST", "/api/v1/fields", d, &f)
		on = append(on, map[string]any{"key": f.Key, "on_create": true, "on_view": true})
	}
	u.api("PUT", "/api/v1/field-config?project=demo", map[string]any{"fields": on}, nil)
	t := u.task("demo", "Payment button stays grey after a coupon", map[string]any{"type": "bug", "estimate": 3, "description": "The total is right, the button does not wake up."})
	return screenWorld{id: t.ID}
}

func (u *U) cfRow(key string) string { return `.yt-fields .fr[data-field="` + key + `"]` }

func (u *U) openRow(key string) {
	u.js(fmt.Sprintf(`document.querySelector(%s).focus()`, jsq(u.cfRow(key))), nil)
	u.key("Enter")
	u.wait("выбор поля "+key, fmt.Sprintf(`!!document.querySelector(%s)`, jsq(u.cfRow(key)+" .yt-pop")))
}

func (u *U) rowShows(key, text string) {
	u.wait(key+" = "+text, fmt.Sprintf(`(() => { const r = document.querySelector(%s); return !!r && !r.querySelector(".yt-pop") && r.querySelector(".v").textContent.includes(%s) })()`,
		jsq(u.cfRow(key)), jsq(text)))
}

func TestBrowserCustomFieldsInline(t *testing.T) {
	uiTest(t, func(u *U) {
		w := u.screenWorld()
		u.openIssue(w.id)

		u.openRow("cf_environment")
		u.key("ArrowDown")
		u.key("Enter")
		u.rowShows("cf_environment", "Production")

		u.openRow("cf_areas")
		// the highlight of the keys follows the mouse, and there is one
		var at []float64
		u.js(`(() => { const r = document.querySelectorAll(".yt-pop .opt")[1].getBoundingClientRect(); return [r.left + 30, r.top + r.height / 2]; })()`, &at)
		u.cdp("Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": at[0], "y": at[1]})
		u.wait("the highlight under the mouse", `(() => { const o = [...document.querySelectorAll(".yt-pop .opt")]; return o[1].classList.contains("cur") && o.filter((x) => x.classList.contains("cur")).length === 1; })()`)
		u.cdp("Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": 2, "y": 2})
		u.key("ArrowUp")
		u.key(" ")
		u.key("ArrowDown")
		u.key(" ")
		u.key("Tab")
		u.rowShows("cf_areas", "Catalogue")

		u.openRow("cf_build")
		u.typeText("2.4.1-rc3")
		u.key("Enter")
		u.rowShows("cf_build", "2.4.1-rc3")

		u.openRow("cf_customers_hit")
		u.typeText("128")
		u.key("Enter")
		u.rowShows("cf_customers_hit", "128")

		u.openRow("cf_seen_on")
		u.js(`document.querySelector(".yt-pop input[type=date]").value = "2026-03-04"`, nil)
		u.key("Enter")
		u.rowShows("cf_seen_on", "Mar")

		u.openRow("cf_tester")
		u.typeText("Mia")
		u.key("Enter")
		u.rowShows("cf_tester", "Mia")

		u.openRow("cf_report")
		u.typeText("https://example.org/report/17")
		u.key("Enter")
		u.rowShows("cf_report", "example.org/report/17")

		u.openRow("cf_steps_to_reproduce")
		u.typeText("Add a coupon")
		u.key("Enter")
		u.typeText("Press Pay")
		u.key("Ctrl+Enter")
		u.rowShows("cf_steps_to_reproduce", "Press Pay")

		got := u.get(w.id)
		b, _ := json.Marshal(got.Fields)
		for _, want := range []string{`"production"`, `["checkout","catalogue"]`, `"2.4.1-rc3"`, `128`, `"2026-03-04"`, `"mia"`, `report/17`, `Add a coupon\nPress Pay`} {
			if !strings.Contains(string(b), want) {
				u.Errorf("no %s in %s", want, b)
			}
		}

		// clearing from the keyboard
		u.openRow("cf_build")
		u.js(`document.querySelector(".yt-pop input").value = ""`, nil)
		u.key("Enter")
		u.rowShows("cf_build", "—")

		// a choice is taken back with the first line of its list, which says so
		for _, key := range []string{"cf_environment", "cf_tester"} {
			u.openRow(key)
			var says string
			u.js(`document.querySelector('.yt-pop .opt[data-value=""]').textContent.trim()`, &says)
			if says != "Clear" {
				u.Errorf("%s: the line that clears says %q", key, says)
			}
			u.click(`.yt-pop .opt[data-value=""]`)
			u.rowShows(key, "—")
		}
		b, _ = json.Marshal(u.get(w.id).Fields)
		for _, gone := range []string{`"production"`, `"mia"`} {
			if strings.Contains(string(b), gone) {
				u.Errorf("%s is still in %s", gone, b)
			}
		}
	})
}

func TestBrowserCustomFieldsCreate(t *testing.T) {
	uiTest(t, func(u *U) {
		u.screenWorld()
		u.api("PUT", "/api/v1/field-config?project=demo&type=bug", map[string]any{"fields": []any{
			map[string]any{"key": "cf_environment", "required": true},
			map[string]any{"key": "cf_areas", "required": true},
		}}, nil)
		u.open("/backlog?project=demo")
		u.key("n")
		u.wait("форма", `!!document.querySelector("#dlg-issue[open] form[data-screen]")`)
		u.js(`const f = document.querySelector("#dlg-issue form"); f.elements.type.value = "bug"; f.elements.type.dispatchEvent(new Event("change", {bubbles: true})); f.elements.title.value = "Basket loses an item"`, nil)
		u.wait("обязательные помечены", `document.querySelectorAll("#dlg-issue .f-req").length === 2`)
		u.wait("обязательные на виду", `[...document.querySelectorAll("#dlg-issue .f-req")].every((e) => e.offsetParent)`)
		u.click("#dlg-issue button.primary")
		u.wait("браузер держит пустой обязательный", `document.querySelector("#dlg-issue").open && !document.querySelector("#dlg-issue form").checkValidity()`)
		u.js(`document.querySelector("#dlg-issue [data-cf=cf_environment] select").value = "staging"`, nil)
		u.click("#dlg-issue button.primary")
		u.wait("множественный выбор назван", `document.querySelector("#dlg-issue [data-dialog-err]").textContent.includes("Areas")`)
		// the refusal has unfolded the rest
		u.wait("все поля по типам", `[...document.querySelectorAll("#dlg-issue [data-cf]")].filter((e) => e.offsetParent).length === 8`)
		u.js(`const q = (s) => document.querySelector("#dlg-issue " + s);
			q("[data-cf=cf_areas] input[value=delivery]").checked = true; q("[data-cf=cf_build] input").value = "2.5.0";
			q("[data-cf=cf_customers_hit] input").value = "7"; q("[data-cf=cf_seen_on] input").value = "2026-03-05";
			q("[data-cf=cf_tester] input").value = "Mia Stone"; q("[data-cf=cf_report] input").value = "https://example.org/r/2";
			q("[data-cf=cf_steps_to_reproduce] textarea").value = "one\ntwo"`, nil)
		u.click("#dlg-issue button.primary")
		u.wait("создана", `!document.querySelector("#dlg-issue").open`)
		var list struct {
			Items []map[string]any `json:"items"`
		}
		u.api("GET", "/api/v1/issues?project=demo&q=Basket", nil, &list)
		if len(list.Items) != 1 {
			u.Fatalf("%v", list.Items)
		}
		b, _ := json.Marshal(list.Items[0]["fields"])
		for _, want := range []string{"staging", "delivery", "2.5.0", "7", "2026-03-05", `"mia"`, "example.org/r/2", `one\ntwo`} {
			if !strings.Contains(string(b), want) {
				u.Errorf("no %s in %s", want, b)
			}
		}
	})
}

// Hiding a system field for a type takes it off the page and the forms of that type only.
func TestBrowserScreenHidesAndOrders(t *testing.T) {
	uiTest(t, func(u *U) {
		w := u.screenWorld()
		task := u.task("demo", "Rename the delivery step", nil)
		u.api("PUT", "/api/v1/field-config?type=bug", map[string]any{"fields": []any{
			map[string]any{"key": "value", "on_view": false, "on_create": false},
			map[string]any{"key": "status", "pos": 5},
		}}, nil)
		u.openIssue(w.id)
		u.wait("у бага нет Value, статус первый", `!document.querySelector(".yt-fields .fr[data-field=value]") && document.querySelector(".yt-fields .fr").dataset.field === "status"`)
		u.viewport(390, 800)
		u.wait("на телефоне четыре поля", `[...document.querySelectorAll(".yt-fields .fr")].filter((r) => r.offsetParent).length === 4`)
		u.click(".yt-fields [data-more-fields]")
		u.wait("остальные по нажатию", `[...document.querySelectorAll(".yt-fields .fr")].filter((r) => r.offsetParent).length > 12`)
		u.viewport(1280, 900)
		u.openIssue(task.ID)
		u.wait("у задачи Value есть", `!!document.querySelector(".yt-fields .fr[data-field=value]")`)

		u.open("/backlog?project=demo")
		u.key("n")
		u.wait("форма", `!!document.querySelector("#dlg-issue[open] form[data-screen]")`)
		value := `getComputedStyle(document.querySelector("#dlg-issue select[name=value]").closest("label")).display`
		u.click("#dlg-issue [data-create-more]")
		u.wait("у задачи Value в форме", value+` !== "none"`)
		u.js(`const f = document.querySelector("#dlg-issue form"); f.elements.type.value = "bug"; f.elements.type.dispatchEvent(new Event("change", {bubbles: true}))`, nil)
		u.wait("у бага Value в форме нет", value+` === "none"`)
	})
}

// TestBrowserFieldShots — только с FIELD_SHOTS=каталог
func TestBrowserFieldShots(t *testing.T) {
	dir := os.Getenv("FIELD_SHOTS")
	if dir == "" {
		t.Skip("FIELD_SHOTS не задан")
	}
	uiTest(t, func(u *U) {
		w := u.screenWorld()
		u.api("PUT", "/api/v1/field-config?project=demo&type=bug", map[string]any{"fields": []any{
			map[string]any{"key": "cf_environment", "required": true}}}, nil)
		u.patch(w.id, map[string]any{"fields": map[string]any{"cf_environment": "production", "cf_areas": []string{"checkout", "delivery"},
			"cf_build": "2.4.1", "cf_customers_hit": 128, "cf_seen_on": "2026-03-04", "cf_tester": "mia",
			"cf_report": "https://example.org/report/17", "cf_steps_to_reproduce": "Add a coupon\nPress Pay"}})
		snap := func(name string) {
			time.Sleep(200 * time.Millisecond)
			var out struct {
				Data string `json:"data"`
			}
			if err := u.p.call(u.ctx, "Page.captureScreenshot", map[string]any{"format": "png"}, &out); err != nil {
				u.Fatalf("%v", err)
			}
			b, _ := base64.StdEncoding.DecodeString(out.Data)
			os.WriteFile(filepath.Join(dir, name+".png"), b, 0o644)
		}
		for _, v := range []struct {
			name string
			w, h int
			dark bool
		}{{"desktop", 1280, 1100, false}, {"phone", 390, 844, false}, {"desktop-dark", 1280, 1100, true}, {"phone-dark", 390, 844, true}} {
			u.dark(v.dark)
			u.viewport(v.w, v.h)
			u.openIssue(w.id)
			snap("issue-" + v.name)
			if v.w < 700 {
				u.click(".yt-fields [data-more-fields]")
				u.shot(filepath.Join(dir, "issue-all-"+v.name+".png"), v.w)
				u.viewport(v.w, v.h)
			}
			u.open("/backlog?project=demo")
			u.key("n")
			u.wait("форма", `!!document.querySelector("#dlg-issue[open] form[data-screen]")`)
			u.js(`const f = document.querySelector("#dlg-issue form"); f.elements.type.value = "bug"; f.elements.type.dispatchEvent(new Event("change", {bubbles: true})); f.elements.title.value = "Basket loses an item"`, nil)
			u.wait("обязательное", `!!document.querySelector("#dlg-issue .f-req")`)
			snap("create-" + v.name)
			u.click("#dlg-issue [data-create-more]")
			snap("create-all-" + v.name)
			u.click("#dlg-issue [data-create-more]")
		}
	})
}
