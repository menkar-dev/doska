package web

import (
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

func TestUnknownNameIsRefusedBeforeItIsInstalled(t *testing.T) {
	e := newExtEnv(t)
	id := e.card(t, "x")
	const slip = `if e.issue.title == "never" then doska.pik({}, 1) end return doska.refuse("old")`
	files := edFiles("1.0.0", slip, edCase)
	if got := string(e.owner.want(t, "POST", "/api/v1/extensions/check", map[string]any{"files": files}, 200)); !strings.Contains(got, `"file":"main.lua","line":2,"column":40`) || !strings.Contains(got, "perhaps doska.pick") {
		t.Errorf("the editor: %s", got)
	}
	if got := e.save(t, files, true, 400); !strings.Contains(got, "main.lua:2:40") {
		t.Errorf("saving: %s", got)
	}
	bad := extZip(t, "note", "1.0.0", files[1].Text)
	e.owner.want(t, "POST", "/api/v1/extensions", map[string]any{"package": bad}, 400)

	// what an earlier board has let in goes on working
	e.install(t, "note", "1.0.0", `doska.rule.status(function() end)`)
	_, err := e.st.DB.Exec(`UPDATE extension_versions SET package = ? WHERE extension = 'note'`, bad)
	store.Must(t, err)
	e.use(t, "note", "infra", false)
	service.New(e.st) // as after a restart: the package is compiled anew
	if got := e.move(t, id, "in_progress", false, 400); !strings.Contains(got, "old") {
		t.Errorf("the installed rule: %s", got)
	}
}

func TestPrintIsInTheTestsAndNowhereElse(t *testing.T) {
	e := newExtEnv(t)
	id := e.card(t, "a private title")
	files := append(edFiles("1.0.0", `local say = require "lib.say" say(e.issue.title) if e.to.key == "review" then error("broken") end`,
		`test("prints", { issue = { title = "made up" }, from = "in_progress", to = "qa", want = "pass" })`),
		edFile{"lib/say.lua", `return function(x) print("PRINTED", x) end`})
	if got := string(e.owner.want(t, "POST", "/api/v1/extensions/test", map[string]any{"files": files}, 200)); !strings.Contains(got, `"printed":"PRINTED\tmade up"`) {
		t.Errorf("the tests: %s", got)
	}
	e.save(t, files, true, 201)
	e.owner.want(t, "PUT", "/api/v1/extensions/note", map[string]any{"version": e.seq(t, "1.0.0")}, 200)
	e.use(t, "note", "infra", false)
	e.move(t, id, "in_progress", false, 200)
	e.move(t, id, "review", false, 200)
	// the call that broke says why, and not what it printed
	for _, got := range []string{e.history(t, id), string(e.owner.want(t, "GET", "/api/v1/extensions/note", nil, 200))} {
		if i := strings.Index(got, "broken"); i < 0 {
			t.Errorf("no error: %s", got)
		}
		if strings.Contains(strings.ReplaceAll(got, `print(\"PRINTED\"`, ""), "PRINTED") {
			t.Errorf("print is stored: %s", got)
		}
	}
}
