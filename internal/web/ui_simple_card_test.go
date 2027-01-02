//go:build ui

package web

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func (u *U) openCard(id int64) {
	u.click(fmt.Sprintf(`.scard[data-id="%d"] .stitle`, id))
	u.wait("the card window", `!!document.querySelector("[data-cardwin]")`)
}

// Opens the popover and picks the item.
func (u *U) pick(name, item string) {
	u.clickUntil(`[data-pop="`+name+`"]`, "popover "+name, `!document.querySelector('[data-cpop="`+name+`"]').hidden`)
	u.click(`[data-cpop="` + name + `"] ` + item)
}

func (u *U) waitField(desc, sel, want string) {
	u.wait(desc, fmt.Sprintf(`document.querySelector(%s)?.textContent.trim() === %s`, jsq(sel), jsq(want)))
}

func TestBrowserSimpleCard(t *testing.T) {
	uiTest(t, func(u *U) {
		u.simpleProject("fair", "Winter fair")
		u.person("tom")
		u.login()
		task := u.task("fair", "Compare prices", map[string]any{"status": "todo", "assignee": "tom"})
		u.open("/?project=fair")
		u.openCard(task.ID)
		u.wait("the board is behind", `document.querySelector(".sb").inert && document.querySelector("header.top").inert`)

		u.click(`[data-open-edit="title"]`)
		u.fill(`[data-editor]`, "Compare the prices")
		u.key("Enter")
		u.waitField("the title", `[data-open-edit="title"]`, "Compare the prices")
		u.wait("focus is back", `document.activeElement.dataset.f === "title"`)

		u.click(`[data-open-edit="description"]`)
		u.fill(`[data-editor]`, "Three tents")
		// A board refresh keeps the open field, its text and the caret.
		u.js(`document.querySelector("[data-editor]").setSelectionRange(3, 3)`, nil)
		u.js(`window.TB.refresh()`, nil)
		u.wait("the field is still open", `document.activeElement.dataset.f === "editor" && document.activeElement.value === "Three tents" && document.activeElement.selectionStart === 3`)
		u.click(`[data-edit-save]`)
		u.waitField("the description", `.cdesc .md`, "Three tents")

		u.fill(`[data-form="card-item"] input`, "Ask about delivery")
		u.key("Enter")
		u.wait("the item", `document.querySelectorAll(".ck li").length === 1`)
		u.wait("ready for the next", `document.activeElement.dataset.f === "new-item" && document.activeElement.value === ""`)
		u.click(`.ck [data-check]`)
		u.wait("checked", `!!document.querySelector(".ck li.d") && document.querySelector(".cblock h3 span").textContent === "1 / 1"`)
		u.click(`.ck [data-open-edit]`)
		u.fill(`[data-editor]`, "Ask about the delivery")
		u.key("Enter")
		u.waitField("the item renamed", `.ck [data-open-edit]`, "Ask about the delivery")

		u.clickUntil(`[data-pop="who"]`, "people", `!document.querySelector('[data-cpop="who"]').hidden`)
		u.js(`window.TB.refresh()`, nil)
		u.wait("the popover is still open", `!document.querySelector('[data-cpop="who"]').hidden`)
		u.key("Escape")
		u.wait("closed, focus on its button", `document.querySelector('[data-cpop="who"]').hidden && document.activeElement.dataset.f === "who"`)
		u.pick("who", `[data-set-who="owner"]`)
		u.wait("given", `document.querySelector("[data-who]").textContent.includes("Owner")`)
		u.wait("focus is back", `document.activeElement.dataset.f === "who"`)

		u.clickUntil(`[data-pop="due"]`, "due", `!document.querySelector('[data-cpop="due"]').hidden`)
		u.setValue(`[data-due-input]`, "2031-01-12")
		u.click(`[data-due-save]`)
		u.waitField("due", `[data-due]`, "Jan 12")

		u.clickUntil(`[data-pop="labels"]`, "labels", `!document.querySelector('[data-cpop="labels"]').hidden`)
		u.fill(`[data-form="card-label"] input`, "money")
		u.key("Enter")
		u.wait("the label", `document.querySelector("[data-labels]").textContent.includes("money")`)
		u.key("Escape")

		// Typed text survives a board refresh.
		u.fill(`[data-form="card-comment"] textarea`, "Four shops answered.")
		u.refreshEvery(200)
		u.wait("kept", `document.querySelector('[data-form="card-comment"] textarea').value === "Four shops answered."`)
		u.slowRefresh()
		u.key("Enter")
		u.wait("the comment", `document.querySelector(".cwin .cm .md")?.textContent.trim() === "Four shops answered."`)

		file := filepath.Join(u.t.TempDir(), "prices.csv")
		os.WriteFile(file, []byte("a;1\n"), 0o644)
		u.attach(`[data-attach-input]`, file)
		u.wait("the file", `document.querySelector(".cfiles .nm")?.textContent === "prices.csv"`)

		u.pick("col", `[data-set-column="in_progress"]`)
		u.wait("moved", `!!document.querySelector('.sc[data-col="in_progress"] .scard') && document.querySelector('[data-pop="col"]').textContent.trim() === "In progress"`)

		u.key("Escape")
		u.wait("closed", `location.pathname === "/" && !document.querySelector("[data-cardwin]")`)

		got := u.get(task.ID)
		if got.Title != "Compare the prices" || got.Description != "Three tents" || got.Assignee != "owner" || got.Due != "2031-01-12" ||
			got.Status != "in_progress" || len(got.Tags) != 1 {
			u.Errorf("saved: %+v", got)
		}
		u.api("PUT", "/api/v1/projects/fair/mode", map[string]any{"mode": "full"}, nil)
		u.open(fmt.Sprintf("/browse/%d", task.ID))
		u.wait("the full page", `!!document.querySelector("article.yt-issue")`)
		for _, want := range []string{"Compare the prices", "Three tents", "Ask about the delivery", "Four shops answered.", "prices.csv", "money"} {
			if !u.jsBool(fmt.Sprintf(`document.querySelector("article.yt-issue").textContent.includes(%s)`, jsq(want))) {
				u.Errorf("the full mode does not show %q", want)
			}
		}
	})
}

func TestBrowserSimpleCardPhone(t *testing.T) {
	uiTest(t, func(u *U) {
		u.simpleProject("fair", "Winter fair")
		u.login()
		task := u.task("fair", "Compare prices for the tents and the long tables of the school", nil)
		u.viewport(390, 844)
		u.open("/?project=fair")
		u.openCard(task.ID)
		u.wait("the whole screen", `(() => { const r = document.querySelector(".cwin").getBoundingClientRect(); return r.left === 0 && r.top === 0 && r.width === 390; })()`)
		if u.jsBool(`document.querySelector(".cshade").scrollWidth > 390`) {
			u.Errorf("the window scrolls sideways: %s", u.jsStr(`[...document.querySelectorAll(".cshade *")].filter((e) => e.getBoundingClientRect().right > 390).map((e) => e.tagName + "." + e.className + " " + e.getBoundingClientRect().right).slice(0, 8).join("; ") + " sw=" + document.querySelector(".cshade").scrollWidth + " cw=" + document.querySelector(".cshade").clientWidth`))
		}
		u.clickUntil(`[data-pop="col"]`, "columns", `!document.querySelector('[data-cpop="col"]').hidden`)
		u.wait("a sheet at the bottom", `Math.round(document.querySelector('[data-cpop="col"]').getBoundingClientRect().bottom) === window.innerHeight`)
		u.click(`[data-set-column="done"]`)
		u.wait("finished", `document.querySelector('[data-pop="col"]').textContent.trim() === "Done"`)
		u.click(`[data-close]`)
		u.wait("closed", `!document.querySelector("[data-cardwin]") && !!document.querySelector('.sc[data-col="done"] .scard')`)
	})
}

func TestBrowserSimpleColumnFinished(t *testing.T) {
	uiTest(t, func(u *U) {
		u.simpleProject("fair", "Winter fair")
		u.task("fair", "Stage lights", map[string]any{"status": "waiting_owner"})
		u.login()
		u.open("/?project=fair")
		const col = `.sc[data-col="waiting_owner"]`
		press := func() {
			u.clickUntil(col+` [data-col-menu]`, "menu", `!document.querySelector("[data-col-pop]").hidden`)
			u.click(`[data-col-pop] [data-act="finished"]`)
		}
		// Unmarked, the column is what it was.
		for _, want := range []string{"done", "waiting"} {
			press()
			u.wait(want, `document.querySelector('`+col+`').dataset.cat === "`+want+`"`)
			u.wait("focus on the menu button", `document.activeElement.matches('`+col+` [data-col-menu]')`)
		}
		if asked := u.dialogs(); len(asked) != 2 || !strings.Contains(asked[0], "1") || !strings.Contains(asked[1], "1") {
			u.Errorf("asked with the number of cards: %q", asked)
		}
		u.clickUntil(col+` [data-col-menu]`, "menu", `!document.querySelector("[data-col-pop]").hidden`)
		u.wait("unchecked", `document.querySelector('[data-act="finished"]').getAttribute("aria-checked") === "false"`)
	})
}

func TestBrowserSimpleCardConflictAndClose(t *testing.T) {
	uiTest(t, func(u *U) {
		u.simpleProject("fair", "Winter fair")
		u.login()
		task := u.task("fair", "Compare prices", map[string]any{"status": "todo", "description": "Two tents"})
		u.open("/?project=fair")
		u.openCard(task.ID)
		u.wait("the card is ready", `document.querySelector("header.top").inert`)
		issue := fmt.Sprintf("/api/v1/issues/%d", task.ID)

		u.click(`.cdesc [data-open-edit].md`)
		u.fill(`[data-editor]`, "Three tents")
		u.send("PATCH", issue, `{"description":"Four tents","title":"Compare"}`)
		u.click(`[data-edit-save]`)
		u.wait("the conflict is told", `document.querySelector("#toast").className.includes("show")`)
		u.wait("the text stays", `document.querySelector("[data-editor]").value === "Three tents"`)
		u.click(`[data-edit-save]`)
		u.waitField("the second save replaces", `.cdesc .md`, "Three tents")

		// The close question does not send a conflicting title.
		u.click(`[data-open-edit="title"]`)
		u.fill(`[data-editor]`, "Mine")
		u.send("PATCH", issue, `{"title":"Theirs"}`)
		u.key("Enter")
		u.wait("the title conflict is told", `document.querySelector("#toast").className.includes("show") && document.querySelector("[data-editor]")?.value === "Mine"`)
		u.dismissNextDialog()
		u.click(`[data-close]`)
		u.wait("asked about the title", `sessionStorage.getItem("__dlg")?.includes("not saved") && !document.querySelector("dialog[open]")`)
		if got := u.jsStr(fmt.Sprintf(`fetch(%s).then((r) => r.json()).then((x) => x.title)`, jsq(issue))); got != "Theirs" {
			t.Errorf("title after the question: %q", got)
		}
		u.js(`sessionStorage.removeItem("__dlg")`, nil)
		u.js(`document.querySelector("[data-editor]").focus()`, nil)
		u.key("Escape")

		// A label added by another person is not wiped by one added here.
		u.send("PATCH", issue, `{"tags":["food"],"create_labels":true}`)
		u.clickUntil(`[data-pop="labels"]`, "labels", `!document.querySelector('[data-cpop="labels"]').hidden`)
		u.fill(`[data-form="card-label"] input`, "money")
		u.key("Enter")
		u.wait("both labels", `["food", "money"].every((x) => document.querySelector("[data-labels]").textContent.includes(x))`)
		u.key("Escape")

		// Unsaved text is asked about.
		u.fill(`[data-form="card-comment"] textarea`, "Not sent yet")
		u.dismissNextDialog()
		u.click(`[data-close]`)
		u.wait("asked, still here", `sessionStorage.getItem("__dlg")?.includes("not saved") && !document.querySelector("dialog[open]")`)
		u.wait("the text is kept", `document.querySelector('[data-form="card-comment"] textarea').value === "Not sent yet"`)
		u.click(`[data-close]`)
		u.wait("closed", `!document.querySelector("[data-cardwin]") && !!document.querySelector(".sc")`)
	})
}
