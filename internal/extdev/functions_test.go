package extdev

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/luarule"
)

func TestUnknownNameIsNamedWithItsPlace(t *testing.T) {
	found, err := Check(context.Background(), with("main.lua", "doska.rule.status(function(e)\n  if e.who == \"\" then doska.pik({}, 1) end\nend)"))
	if err != nil || len(found) != 1 {
		t.Fatalf("%v %v", found, err)
	}
	p := found[0]
	if p.File != "main.lua" || p.Line != 2 || p.Column != 29 || !strings.Contains(p.Err.Error(), "perhaps doska.pick") {
		t.Errorf("%+v", p)
	}
	m, _ := i18n.Nested(p.Err).(i18n.M)
	if got := m.Text(i18n.LangRU); !strings.Contains(got, "может быть, doska.pick") {
		t.Errorf("in Russian: %s", got)
	}
}

func TestPrintIsShownWithTheCases(t *testing.T) {
	dir := newExt(t)
	put(t, dir, "lib/say.lua", `return { hello = function(e) print("moves to", e.to.key) end }`)
	put(t, dir, "main.lua", `local say = require "lib.say"
doska.rule.status(function(e) say.hello(e) print("two") end)`)
	put(t, dir, "tests/rule.lua", `test("passes", { from = "to_do", to = "done", want = "pass" })`)
	if code, out := run("test", dir); code != exitOK || !strings.Contains(out, "tests/rule.lua:1: passes prints:\n  moves to\tdone\n  two\n") {
		t.Errorf("%d %s", code, out)
	}

	many := with("main.lua", `doska.rule.status(function() print(("x"):rep(20000)) end)`)
	for i := range many {
		if many[i].Name == "tests/rule.lua" {
			many[i].Text = `for i = 1, 40 do test("n" .. i, { from = "to_do", to = "done", want = "pass" }) end`
		}
	}
	done, _, err := RunAll(context.Background(), many)
	if err != nil {
		t.Fatal(err)
	}
	all := 0
	for _, o := range done {
		if all += len(o.Got.Printed); !strings.HasSuffix(o.Got.Printed, luarule.PrintCut) {
			t.Errorf("%s: not marked as cut", o.Case.Name)
		}
	}
	if len(done) != 40 || all > maxPrinted+1000 {
		t.Errorf("%d cases print %d bytes", len(done), all)
	}
}

func TestDocsNameEveryFunction(t *testing.T) {
	for _, file := range []string{"../../docs/extensions.md", "../../docs/extensions.ru.md"} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range luaapi.Helpers {
			if !strings.Contains(string(raw), "\n| `doska."+f.Name+"(") {
				t.Errorf("%s: no doska.%s", file, f.Name)
			}
		}
		for _, f := range luaapi.Globals {
			if !strings.Contains(string(raw), "\n| `"+f.Name) {
				t.Errorf("%s: no %s", file, f.Name)
			}
		}
	}
}
