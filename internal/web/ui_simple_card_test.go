//go:build ui

package web

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

func (u *U) openCard(id int64) {
	u.click(fmt.Sprintf(`.scard[data-id="%d"] .stitle`, id))
	u.wait("the card window", `!!document.querySelector("[data-cardwin]")`)
}

// opens the popover and picks the item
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
		// a refresh of the board keeps the open field, its text and the caret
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

		// typed text survives a refresh of the board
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
		// unmarked, the column is what it was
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

// screenshots next to the mock-ups go to CARD_SHOTS
func TestBrowserSimpleCardShots(t *testing.T) {
	dir := os.Getenv("CARD_SHOTS")
	if dir == "" {
		t.Skip("CARD_SHOTS is not set")
	}
	os.MkdirAll(dir, 0o755)
	uiTest(t, func(u *U) {
		ctx := context.Background()
		if err := u.st.SetPassword(ctx, store.OwnerUser, "owner-password-1"); err != nil {
			u.Fatalf("password: %v", err)
		}
		u.simpleProject("fair", "Winter fair")
		for _, n := range []string{"mia", "tom", "ana"} {
			u.person(n)
		}
		u.loginUser("owner", "owner-password-1")
		u.send("POST", "/api/v1/users", `{"kind":"agent","name":"scout","agent_role":"dev"}`)
		u.api("POST", "/api/v1/labels", map[string]any{"key": "money", "name": "Money", "color": "#b54708"}, nil)
		// people become known by their cards
		for _, n := range []string{"mia", "tom", "ana"} {
			u.task("fair", "Borrow two long tables", map[string]any{"assignee": n})
		}
		items := func(names ...string) map[string]any {
			var add []any
			for _, n := range names {
				add = append(add, map[string]any{"text": n})
			}
			return map[string]any{"cf_dod": map[string]any{"add": add}}
		}
		mk := func(status string) int64 {
			task := u.task("fair", "Compare prices for the tents", map[string]any{"status": status, "tags": []string{"money"}, "due": "2031-01-12",
				"description": "We need three tents, 3 × 3 m, for one day. Delivery on Friday evening is a plus."})
			u.patch(task.ID, map[string]any{"fields": items("Find five rental shops", "Write down the prices", "Ask about delivery", "Suggest the best one")})
			return task.ID
		}
		busy, free := mk("in_progress"), mk("todo")
		var ids []string
		for _, it := range u.get(busy).Fields["cf_dod"].Items[:2] {
			ids = append(ids, it.ID)
		}
		u.patch(busy, map[string]any{"fields": map[string]any{"cf_dod": map[string]any{"check": ids}}})
		upload := func(id int64, name, mime, js string) {
			u.jsStr(fmt.Sprintf(`(async () => { const body = await (%s); const r = await fetch("/api/v1/issues/%d/attachments", {method: "POST", body, headers: {"X-Filename": %s, "Content-Type": %s}}); return String(r.status); })()`,
				js, id, jsq(name), jsq(mime)))
		}
		png := `new Promise((ok) => { const c = document.createElement("canvas"); c.width = 44; c.height = 32; const g = c.getContext("2d");
  g.fillStyle = "#9db4f5"; g.fillRect(0, 0, 44, 32); g.fillStyle = "#fff"; g.beginPath(); g.moveTo(6, 26); g.lineTo(22, 9); g.lineTo(38, 26); g.fill();
  g.fillStyle = "#3b5bdb"; g.beginPath(); g.moveTo(22, 9); g.lineTo(27, 26); g.lineTo(17, 26); g.fill(); g.fillStyle = "#2b8a3e"; g.fillRect(0, 26, 44, 6); c.toBlob(ok); })`
		upload(busy, "yard-plan.png", "image/png", png)
		upload(free, "yard-plan.png", "image/png", png)
		upload(busy, "prices.csv", "text/csv", `new Blob(["a;1"])`)
		if _, err := u.st.Comment(ctx, busy, "scout", "Four shops answered. The cheapest is 60 a day, without delivery."); err != nil {
			u.Fatalf("comment: %v", err)
		}
		if _, err := u.st.Comment(ctx, busy, "tom", "I can pick them up in my van."); err != nil {
			u.Fatalf("comment: %v", err)
		}

		u.send("PUT", "/api/v1/projects/fair/launch", `{"enabled":true,"limit":2}`)
		var runner struct{ Token string }
		u.js(`fetch("/api/v1/projects/fair/runners", {method: "POST", headers: {"Content-Type": "application/json"}, body: '{"name":"laptop"}'}).then((r) => r.json())`, &runner)
		u.send("POST", fmt.Sprintf("/api/v1/issues/%d/launch", busy), `{"agent":"scout"}`)
		stream := openStream(t, u.base, runner.Token)
		stream.want(t, "hello", "wake")
		run := u.runnerRun(runner.Token)
		u.runnerCall(runner.Token, "claim", run, `{"claim":"claim-of-browser-test"}`)
		u.runnerCall(runner.Token, "heartbeat", run, `{"claim":"claim-of-browser-test","running":true}`)

		scheme := func(id int64, suffix string, open string) {
			for _, dark := range []bool{false, true} {
				theme := "light"
				if dark {
					theme = "dark"
				}
				u.dark(dark)
				for _, size := range []struct {
					name string
					w, h int
				}{{"desktop", 1440, 900}, {"phone", 390, 0}} {
					u.viewport(size.w, max(size.h, 844))
					u.open(fmt.Sprintf("/browse/%d", id))
					u.wait("window", `!!document.querySelector("[data-cardwin]")`)
					h := size.h
					if h == 0 {
						h = max(844, u.jsInt(`document.querySelector(".cwin").scrollHeight`))
					}
					u.viewport(size.w, h)
					if open != "" {
						u.clickUntil(open, "popover", `[...document.querySelectorAll("[data-cpop]")].some((p) => !p.hidden)`)
					}
					u.snap(filepath.Join(dir, fmt.Sprintf("%s-%s-%s.png", suffix, size.name, theme)))
				}
			}
		}
		scheme(busy, "5-card", "")
		scheme(free, "5b-card-give", `[data-pop="who"]`)
	})
}

// the viewport as it is, unlike shot
func (u *U) snap(file string) {
	var out struct {
		Data string `json:"data"`
	}
	u.wait("images", `[...document.images].every((i) => i.complete)`)
	if err := u.p.call(u.ctx, "Page.captureScreenshot", map[string]any{"format": "png"}, &out); err != nil {
		u.Fatalf("screenshot: %v", err)
	}
	b, _ := base64.StdEncoding.DecodeString(out.Data)
	if err := os.WriteFile(file, b, 0o644); err != nil {
		u.Fatalf("screenshot: %v", err)
	}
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

		// a title in conflict is not sent by the question about closing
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

		// a label another person added is not wiped by one added here
		u.send("PATCH", issue, `{"tags":["food"],"create_labels":true}`)
		u.clickUntil(`[data-pop="labels"]`, "labels", `!document.querySelector('[data-cpop="labels"]').hidden`)
		u.fill(`[data-form="card-label"] input`, "money")
		u.key("Enter")
		u.wait("both labels", `["food", "money"].every((x) => document.querySelector("[data-labels]").textContent.includes(x))`)
		u.key("Escape")

		// unsaved text is asked about
		u.fill(`[data-form="card-comment"] textarea`, "Not sent yet")
		u.dismissNextDialog()
		u.click(`[data-close]`)
		u.wait("asked, still here", `sessionStorage.getItem("__dlg")?.includes("not saved") && !document.querySelector("dialog[open]")`)
		u.wait("the text is kept", `document.querySelector('[data-form="card-comment"] textarea').value === "Not sent yet"`)
		u.click(`[data-close]`)
		u.wait("closed", `!document.querySelector("[data-cardwin]") && !!document.querySelector(".sc")`)
	})
}
