//go:build ui

package web

import (
	"fmt"
	"strings"
	"testing"
)

func (u *U) simpleProject(key, name string) {
	u.api("POST", "/api/v1/projects", map[string]any{"key": key, "name": name, "mode": "simple"}, nil)
}

// The card ids of a column, top down.
func (u *U) column(key string) string {
	return u.jsStr(fmt.Sprintf(`[...document.querySelectorAll('.sc[data-col=%s] .scard')].map((c) => c.dataset.id).join(" ")`, jsq(key)))
}

func (u *U) waitColumn(key string, want ...int64) {
	u.wait("column "+key+" is "+ids(want...), fmt.Sprintf(`[...document.querySelectorAll('.sc[data-col=%s] .scard')].map((c) => c.dataset.id).join(" ") === %s`, jsq(key), jsq(ids(want...))))
}

func (u *U) columns() string {
	return u.jsStr(`[...document.querySelectorAll(".sc")].map((s) => s.dataset.label).join(",")`)
}

func (u *U) waitColumns(want string) {
	u.wait("columns "+want, fmt.Sprintf(`[...document.querySelectorAll(".sc")].map((s) => s.dataset.label).join(",") === %s`, jsq(want)))
}

// Drags the card onto the upper half of card before, or below the cards of the column.
func (u *U) dragCard(id int64, col string, before int64) {
	to := fmt.Sprintf(`.sc[data-col="%s"] h2`, col)
	y := `r.bottom + 400`
	if before != 0 {
		to = fmt.Sprintf(`.scard[data-id="%d"]`, before)
		y = `r.top + 2`
	}
	var accepted bool
	u.js(fmt.Sprintf(`((src, dst) => {
  const c = document.querySelector(src), t = document.querySelector(dst), dt = new DataTransfer();
  const fire = (el, type) => { const r = el.getBoundingClientRect();
    const ev = new DragEvent(type, {bubbles: true, cancelable: true, dataTransfer: dt, clientX: r.left + 10, clientY: %s});
    el.dispatchEvent(ev); return ev.defaultPrevented; };
  fire(c, "dragstart");
  const ok = fire(t, "dragover"); if (ok) fire(t, "drop"); fire(c, "dragend");
  return ok; })(%s, %s)`, y, jsq(fmt.Sprintf(`.scard[data-id="%d"]`, id)), jsq(to)), &accepted)
	if !accepted {
		u.Fatalf("the column %s refused the card", col)
	}
}

func (u *U) cardID(title string) int64 {
	return int64(u.jsInt(fmt.Sprintf(`Number([...document.querySelectorAll(".scard")].find((c) => c.querySelector(".stitle").textContent === %s)?.dataset.id || 0)`, jsq(title))))
}

func (u *U) addCard(col, title string) int64 {
	if !u.jsBool(fmt.Sprintf(`!!document.querySelector('.sc[data-col="%s"] .comp')`, col)) {
		u.click(fmt.Sprintf(`.sc[data-col="%s"] [data-add-here]`, col))
	}
	field := fmt.Sprintf(`.sc[data-col="%s"] .comp textarea`, col)
	u.fill(field, title)
	u.key("Enter")
	u.wait("card "+title, fmt.Sprintf(`[...document.querySelectorAll('.sc[data-col="%s"] .stitle')].some((a) => a.textContent === %s)`, col, jsq(title)))
	// The field stays open and empty for the next card.
	u.wait("the field is empty again", fmt.Sprintf(`document.querySelector(%s)?.value === ""`, jsq(field)))
	return u.cardID(title)
}

func TestBrowserSimpleBoardCards(t *testing.T) {
	uiTest(t, func(u *U) {
		u.simpleProject("fair", "Winter fair")
		u.login()
		u.open("/?project=fair")
		// An empty board asks for the first card.
		u.wait("the field of the first column", `document.activeElement.matches('.sc[data-col="todo"] .comp textarea')`)
		a := u.addCard("todo", "Book the yard")
		b := u.addCard("todo", "Print posters")
		c := u.addCard("todo", "Borrow tables")
		u.key("Escape")
		u.wait("the field is closed", `!document.querySelector(".comp")`)
		d := u.addCard("done", "Pick the date")
		x := u.addCard("cancelled", "Hire a band")
		u.waitColumn("todo", a, b, c)

		u.dragCard(c, "todo", a)
		u.waitColumn("todo", c, a, b)
		u.dragCard(b, "done", d)
		u.waitColumn("done", b, d)
		u.waitColumn("todo", c, a)
		u.dragCard(x, "todo", 0)
		u.waitColumn("todo", c, a, x)
		u.open("/?project=fair")
		u.waitColumn("todo", c, a, x)
		u.waitColumn("done", b, d)

		u.js(fmt.Sprintf(`document.querySelector('.scard[data-id="%d"] .stitle').focus()`, x), nil)
		u.key("Alt+ArrowUp")
		u.waitColumn("todo", c, x, a)
		u.wait("focus stays on the card", fmt.Sprintf(`document.activeElement.closest(".scard")?.dataset.id === "%d"`, x))
		u.key("Alt+ArrowRight")
		u.wait("the card went right", fmt.Sprintf(`!!document.querySelector('.sc[data-col="in_progress"] .scard[data-id="%d"]')`, x))
		if got := u.get(x).Status; got != "in_progress" {
			u.Errorf("status %q after the key", got)
		}
		u.open("/?project=fair")
		u.waitColumn("in_progress", x)
		u.waitColumn("todo", c, a)
	})
}

func TestBrowserSimpleBoardColumns(t *testing.T) {
	uiTest(t, func(u *U) {
		u.simpleProject("fair", "Winter fair")
		u.task("fair", "Stage lights", nil)
		u.login()
		u.open("/?project=fair")
		was := u.columns()
		if strings.Count(was, ",") != 4 {
			u.Fatalf("every column is shown: %q", was)
		}

		u.click(`[data-add-column]`)
		u.fill(`[data-col-new]`, "Ask the <school>")
		u.key("Enter")
		u.wait("the column", `!!document.querySelector('.sc[data-col="ask_the_school"]')`)
		if got := u.text(`.sc[data-col="ask_the_school"] h2 .t`); got != "Ask the <school>" {
			u.Errorf("the name %q", got)
		}

		menu := func(col, act string) {
			u.clickUntil(`.sc[data-col="`+col+`"] [data-col-menu]`, "menu", `!document.querySelector("[data-col-pop]").hidden`)
			u.click(`[data-col-pop] [data-act="` + act + `"]`)
		}
		menu("ask_the_school", "rename")
		u.fill(`[data-col-rename]`, "Ask")
		u.key("Enter")
		u.wait("renamed", `document.querySelector('.sc[data-col="ask_the_school"]')?.dataset.label === "Ask"`)

		names := strings.Split(u.columns(), ",")
		menu("ask_the_school", "left")
		i := 0
		for j, n := range names {
			if n == "Ask" {
				i = j
			}
		}
		names[i-1], names[i] = names[i], names[i-1]
		u.waitColumns(strings.Join(names, ","))

		// Dragged by its head onto the first one.
		var accepted bool
		u.js(`(() => { const h = document.querySelector('.sc[data-col="ask_the_school"] h2'), t = document.querySelector('.sc[data-col="todo"]'), dt = new DataTransfer();
  const fire = (el, type) => { const r = el.getBoundingClientRect();
    const ev = new DragEvent(type, {bubbles: true, cancelable: true, dataTransfer: dt, clientX: r.left + 2, clientY: r.top + 10});
    el.dispatchEvent(ev); return ev.defaultPrevented; };
  fire(h, "dragstart"); const ok = fire(t, "dragover"); if (ok) fire(t, "drop"); fire(h, "dragend"); return ok; })()`, &accepted)
		u.wait("first", `document.querySelector(".sc").dataset.col === "ask_the_school"`)

		card := u.cardID("Stage lights")
		menu("todo", "delete")
		u.wait("asks where the cards go", `document.querySelector("#dlg-column").open`)
		u.setValue(`#dlg-column select`, "ask_the_school")
		u.click(`#dlg-column button.primary`)
		u.wait("the column is gone", `!document.querySelector('.sc[data-col="todo"]')`)
		u.waitColumn("ask_the_school", card)

		menu("cancelled", "delete") // the harness accepts the confirmation
		u.wait("the empty column is gone", `!document.querySelector('.sc[data-col="cancelled"]')`)
	})
}

func TestBrowserSimpleBoardReader(t *testing.T) {
	uiTest(t, func(u *U) {
		u.simpleProject("fair", "Winter fair")
		u.task("fair", "Stage lights", nil)
		reader := u.person("reader")
		u.login()
		u.role("fair", reader.ID, "viewer")
		u.logout()
		u.loginUser("reader", "reader-password-1")
		u.open("/?project=fair")
		u.wait("the card", `!!document.querySelector(".scard")`)
		for _, sel := range []string{"[data-add-here]", "[data-add-column]", "[data-col-menu]", "[data-col-pop]", ".comp", `.scard[draggable="true"]`, "h2[draggable]"} {
			if n := u.count(sel); n != 0 {
				u.Errorf("a reader sees %s", sel)
			}
		}
	})
}

func TestBrowserSimpleBoardPhone(t *testing.T) {
	uiTest(t, func(u *U) {
		u.simpleProject("fair", "Winter fair")
		u.task("fair", "A rather long title of a card that has to wrap inside its narrow column", map[string]any{"assignee": "scout"})
		u.login()
		u.viewport(390, 844)
		u.open("/?project=fair")
		u.wait("the board", `!!document.querySelector(".scard")`)
		if w := u.jsInt(`document.documentElement.scrollWidth`); w > 390 {
			u.Errorf("the page scrolls sideways: %d", w)
		}
		if !u.jsBool(`(() => { const b = document.querySelector(".sb"); return b.scrollWidth > b.clientWidth; })()`) {
			u.Errorf("the columns do not scroll inside the board")
		}
		u.click(`[data-add-column]`)
		u.wait("the name of a new column", `!!document.querySelector("[data-col-new]")`)
		u.key("Escape")
		u.click(`[data-find-toggle]`)
		u.wait("find", `document.activeElement.matches(".sb-find input[type=search]")`)
		u.click(`.sc[data-col="todo"] [data-add-here]`)
		u.wait("the field", `!!document.querySelector(".comp textarea")`)
		u.click(`[data-menu-open]`)
		u.wait("menu", `!document.querySelector("#smenu").hidden`)
		if w := u.jsInt(`document.documentElement.scrollWidth`); w > 390 {
			u.Errorf("with the menu the page scrolls sideways: %d", w)
		}
		u.key("Escape")
		u.wait("menu closed", `document.querySelector("#smenu").hidden`)
	})
}

// Opens the board of a simple project with one card.
func (u *U) fairBoard() {
	u.simpleProject("fair", "Winter fair")
	u.task("fair", "Stage lights", nil)
	u.login()
	u.open("/?project=fair")
	u.wait("the card", `!!document.querySelector(".scard")`)
}

// What the 15 s timer does, waited for.
func (u *U) rereadBoard() {
	var done bool
	u.js(`(window.__old = document.querySelector(".sc"), TB.refresh().then(() => !window.__old.isConnected))`, &done)
	if !done {
		u.Fatalf("the board was not read again")
	}
}

func TestBrowserSimpleBoardColumnMenuAfterARefresh(t *testing.T) {
	uiTest(t, func(u *U) {
		u.fairBoard()
		was := strings.Split(u.columns(), ",")
		u.clickUntil(`.sc[data-col="todo"] [data-col-menu]`, "menu", `!document.querySelector("[data-col-pop]").hidden`)
		u.rereadBoard()
		u.wait("the button says the menu is open", `document.querySelector('.sc[data-col="todo"] [data-col-menu]').getAttribute("aria-expanded") === "true"`)
		u.click(`[data-col-pop] [data-act="right"]`)
		was[0], was[1] = was[1], was[0]
		u.waitColumns(strings.Join(was, ","))
	})
}

func TestBrowserSimpleBoardProjectMenuKeepsFocus(t *testing.T) {
	uiTest(t, func(u *U) {
		u.fairBoard()
		u.click(`[data-menu-open]`)
		u.js(`document.querySelector("#smenu a.o").focus()`, nil)
		href := u.jsStr(`document.activeElement.getAttribute("href")`)
		u.rereadBoard()
		u.wait("focus in the project menu", `document.activeElement.matches("#smenu a.o") && document.activeElement.getAttribute("href") === `+jsq(href))
	})
}

func TestBrowserSimpleBoardNewCardTextMoves(t *testing.T) {
	uiTest(t, func(u *U) {
		u.fairBoard()
		u.click(`.sc[data-col="todo"] [data-add-here]`)
		u.fill(`.sc[data-col="todo"] .comp textarea`, "half typed")
		u.click(`.sc[data-col="done"] [data-add-here]`)
		u.wait("the text moved along", `document.querySelector('.sc[data-col="done"] .comp textarea')?.value === "half typed"`)
	})
}

func TestBrowserSimpleBoardKeyNewCard(t *testing.T) {
	uiTest(t, func(u *U) {
		u.fairBoard()
		u.key("n")
		u.wait("n opens a new card", `document.activeElement.matches(".comp textarea")`)
	})
}

func TestBrowserSimpleBoardKeySearch(t *testing.T) {
	uiTest(t, func(u *U) {
		u.fairBoard()
		u.key("/")
		u.wait("/ goes to the search", `document.activeElement.matches(".sb-find input[type=search]")`)
	})
}

func TestBrowserSimpleBoardPhoneSearchAfterARefresh(t *testing.T) {
	uiTest(t, func(u *U) {
		u.fairBoard()
		u.viewport(390, 844)
		u.open("/?project=fair")
		u.rereadBoard()
		u.click(`[data-find-toggle]`)
		u.wait("find", `document.activeElement.matches(".sb-find input[type=search]")`)
		u.js(`document.activeElement.blur()`, nil)
		u.wait("the empty search closes", `!document.querySelector("header.top").classList.contains("finding")`)
	})
}

func TestBrowserSimpleBoardModeSwitch(t *testing.T) {
	uiTest(t, func(u *U) {
		u.simpleProject("fair", "Winter fair")
		u.task("fair", "Stage lights", nil)
		u.login()
		u.open("/?project=fair")
		u.wait("the simple board", `!!document.querySelector(".scard")`)
		for _, mode := range []string{"full", "simple"} {
			u.api("PUT", "/api/v1/projects/fair/mode", map[string]any{"mode": mode}, nil)
			u.js(`(TB.refresh(), true)`, nil)
			simple := mode == "simple"
			u.wait("the page of a "+mode+" project", fmt.Sprintf(`document.readyState === "complete" && document.body.classList.contains("simple") === %v && !!document.querySelector("header.top.s") === %v && !!document.querySelector("#main [data-simple]") === %v`, simple, simple, simple))
		}
	})
}
