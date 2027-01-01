package luarule

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func pack(files ...string) []File {
	var out []File
	for i := 0; i < len(files); i += 2 {
		out = append(out, File{Name: files[i], Source: []byte(files[i+1])})
	}
	return out
}

func answer(files []File, event map[string]any) (string, error) {
	p, err := Compile(files, nil, test)
	if err != nil {
		return "", err
	}
	v, err := p.Run(event, nil, test)
	return v.Text, err
}

func say(expr string) string { return rule(`return doska.warn(tostring(` + expr + `))`) }

func TestHelpers(t *testing.T) {
	issues := []any{
		map[string]any{"key": "A", "closed": false, "n": 1}, map[string]any{"key": "B", "closed": true, "n": 2},
		map[string]any{"key": "C", "closed": false, "n": 2}, "text",
	}
	for expr, want := range map[string]string{
		`#doska.pick({"bug", "ui", "bug"}, "bug")`:                                  "2",
		`#doska.pick({1, 2.0, 3}, 2)`:                                               "1",
		`#doska.pick({}, "bug")`:                                                    "0",
		`#doska.pick(e.list, { closed = false })`:                                   "2",
		`doska.pick(e.list, { closed = false, n = 2 })[1].key`:                      "C",
		`#doska.pick(e.list, { no_such = 1 })`:                                      "0",
		`#doska.pick({3, 5, 8}, function(x) return x > 3 end)`:                      "2",
		`doska.pick({3, 5, 8}, function(x) return x > 3 end)[1]`:                    "5",
		`doska.date_add("2026-12-31", 1)`:                                           "2027-01-01",
		`doska.date_add("2028-03-01", -1)`:                                          "2028-02-29",
		`doska.date_add("2026-12-31", 0, "work")`:                                   "2026-12-31",
		`doska.date_add("2026-12-31", 1, "work")`:                                   "2027-01-01", // a Friday
		`doska.date_add("2026-12-31", 2, "work")`:                                   "2027-01-04",
		`doska.date_add("2027-01-02", 1, "work")`:                                   "2027-01-04", // from a Saturday
		`doska.date_add("2027-01-04", -1, "work")`:                                  "2027-01-01",
		`doska.date_add("2026-12-31", 3.0)`:                                         "2027-01-03",
		`doska.date_diff("2026-12-31", "2027-01-04")`:                               "4",
		`doska.date_diff("2027-01-04", "2026-12-31")`:                               "-4",
		`doska.date_diff("2026-12-31", "2027-01-04", "work")`:                       "2",
		`doska.date_diff("2027-01-04", "2026-12-31", "work")`:                       "-2",
		`doska.date_diff("2026-12-31", "2026-12-31", "work")`:                       "0",
		`doska.date_diff("2026-12-31", doska.date_add("2026-12-31", 3660, "work"))`: "", // further than the limit
		`doska.date_diff("2026-12-31", doska.date_add("2026-12-31", 500), "work")`:  "356",
		`doska.date_add("2026-12-31", doska.date_diff("2026-12-31", "2027-01-20"))`: "2027-01-20",
		`doska.pick("bug", "bug")`:                                                  "",
		`doska.pick({ a = 1 }, 1)`:                                                  "",
		`doska.pick({ 1 }, nil)`:                                                    "",
		`doska.pick({ 1 }, { 1 })`:                                                  "",
		`doska.pick({ 1 }, { status = { key = "x" } })`:                             "",
		`doska.date_add("", 1)`:                                                     "",
		`doska.date_add("2026-02-30", 1)`:                                           "",
		`doska.date_add("2026-12-31", 1.5)`:                                         "",
		`doska.date_add("2026-12-31", 1, "days")`:                                   "",
		`doska.date_add("2026-12-31", 3661)`:                                        "",
		`doska.date_add("9999-12-31", 1)`:                                           "",
		`doska.date_add("2026-12-31", math.mininteger)`:                             "",
	} {
		got, err := answer(pack("main.lua", say(expr)), map[string]any{"list": issues})
		var own *Error
		if want == "" && (!errors.As(err, &own) || !strings.Contains(own.Text, "main.lua:1: doska.")) {
			t.Errorf("%s: %q, %v: no error with its place", expr, got, err)
		} else if want != "" && (err != nil || got != want) {
			t.Errorf("%s: %q %v, want %q", expr, got, err, want)
		}
	}
}

func TestRequire(t *testing.T) {
	lib := `loaded = (loaded or 0) + 1 return { name = "lib" }`
	for name, c := range map[string]struct {
		files []File
		want  string
		bad   string
	}{
		"once, in any order": {pack("a.lua", `a = require "lib.text"`, "lib/text.lua", lib,
			"main.lua", `local b = require("lib.text") `+say(`a == b and b.name .. loaded`)), "lib1", ""},
		"inside the rule":     {pack("lib/text.lua", lib, "main.lua", say(`require("lib.text").name .. loaded`)), "lib1", ""},
		"nothing is returned": {pack("a.lua", `x = 1`, "main.lua", say(`require "a"`)), "true", ""},
		"globals as before":   {pack("a.lua", `function shared() return "yes" end`, "main.lua", say(`shared()`)), "yes", ""},
		"a circle": {pack("a.lua", `require "b"`, "b.lua", "\nrequire \"a\"", "main.lua", say(`1`)), "",
			"b.lua:2: require goes in a circle: a.lua -> b.lua -> a.lua"},
		"itself":  {pack("main.lua", `require "main"`), "", "main.lua -> main.lua"},
		"no file": {pack("main.lua", "\n\nlocal x = require \"lib.txt\""), "", `main.lua:3: require "lib.txt": the package has no file lib/txt.lua`},
		"no way out": {pack("main.lua", `for _, n in ipairs { "string", "os", "io", "../main", "/etc/passwd", "golib", "" } do
  if pcall(require, n) then error("given " .. n) end
end `+say(`"shut"`)), "shut", ""},
		"a caught failure stays": {pack("a.lua", `error("broken", 0)`, "Z.lua", `pcall(require, "a")`, "main.lua", say(`1`)), "", "broken"},
		"time":                   {pack("a.lua", `while true do end`, "main.lua", `require "a"`), "", ErrTime.Error()},
		"memory":                 {pack("a.lua", `local t = {} for i = 1, 1e9 do t[i] = {} end`, "main.lua", `require "a"`), "", "limit"},
	} {
		got, err := answer(c.files, map[string]any{})
		if c.bad == "" && (err != nil || got != c.want) {
			t.Errorf("%s: %q %v, want %q", name, got, err, c.want)
		} else if c.bad != "" && (err == nil || !strings.Contains(err.Error(), c.bad)) {
			t.Errorf("%s: %v, want %q", name, err, c.bad)
		}
	}
}

func printed(t *testing.T, body string) string {
	t.Helper()
	p, err := Compile(pack("main.lua", rule(body)), nil, test)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Run(map[string]any{}, nil, test); err != nil && !strings.Contains(body, "error") && !strings.Contains(body, "while") {
		t.Errorf("without an output: %v", err)
	}
	l := test
	l.Print = &Output{}
	p.Run(map[string]any{}, nil, l)
	return l.Print.String()
}

func TestPrint(t *testing.T) {
	for body, want := range map[string]string{
		`print("a", 1, nil, true) print() print("b\27[1m\7")`:                          "a\t1\tnil\ttrue\n\nb[1m",
		`print("before") error("x")`:                                                   "before",
		`print("before") while true do end`:                                            "before",
		`print(setmetatable({}, { __tostring = function() error("no") end }), "goes")`: "table\tgoes",
		`print("\xff\xfeok")`:                                                          "ok",
	} {
		if got := printed(t, body); got != want {
			t.Errorf("%s: %q, want %q", body, got, want)
		}
	}
	for _, body := range []string{`for i = 1, 1e5 do print("line", i) end`, `print(("я"):rep(1e6))`, `for i = 1, 1e5 do print() end print("x")`} {
		got := printed(t, body)
		if len(got) > MaxPrinted+len(PrintCut) || !strings.HasSuffix(got, PrintCut) || !utf8.ValidString(got) {
			t.Errorf("%s: %d bytes, the end %q", body, len(got), got[max(0, len(got)-20):])
		}
	}
}

func TestPrintOfACallLeftBehind(t *testing.T) {
	drain(t)
	defer drain(t)
	p := compiled(t, `print("started") `+endless)
	l := test
	l.Print, l.Trial = &Output{}, true
	at := time.Now()
	if _, err := p.Run(map[string]any{}, nil, l); !errors.Is(err, ErrTime) || time.Since(at) > time.Second {
		t.Fatal(err)
	}
	if got := l.Print.String(); got != "started" {
		t.Errorf("%q", got)
	}
}

func TestCheckNames(t *testing.T) {
	for src, want := range map[string]string{
		"doska.rule.status(function(e)\n  doska.pik({}, 1)\nend)": "main.lua:2:9 doska.pik doska.pick",
		`doska.dateadd("x")`:                                          "main.lua:1:7 doska.dateadd doska.date_add",
		`doska.rule.statu(1)`:                                         "main.lua:1:12 doska.rule.statu doska.rule.status",
		`doska.rul.status(1)`:                                         "main.lua:1:7 doska.rul doska.rule.status",
		`doska["refuze"]("x")`:                                        "main.lua:1:7 doska.refuze doska.refuse",
		`local doska = doska doska.warm("x")`:                         "main.lua:1:27 doska.warm doska.warn",
		`return doska.zzzzzz`:                                         "main.lua:1:14 doska.zzzzzz ",
		`-- doska.pik and "doska.pik"`:                                "",
		`local s = "doska.pik" local t = [[doska.pik]]`:               "",
		`doska.settings.anything = nil local x = doska.settings.y.z`:  "",
		`doska.refuse("x") doska.warn("y") doska.pick({}, 1)`:         "",
		`doska.date_add("", 1) doska.date_diff("", "")`:               "",
		`doska.util = {} function doska.util.f() end doska.util.f()`:  "",
		`function doska.mine() end doska.mine()`:                      "",
		`doska.a, x, doska.b = 1, 2, 3 print(doska.a, doska.b)`:       "",
		`print(doska.pik, x)`:                                         "main.lua:1:13 doska.pik doska.pick",
		`local doska = {} doska.pik()`:                                "",
		`local doska = doska.rule doska.status(1)`:                    "",
		`local function f(a, doska) return doska.pik end`:             "",
		`for _, doska in ipairs({}) do print(doska.pik) end`:          "",
		`doska = setmetatable({}, { __index = doska }) doska.pik = 1`: "",
		`local x = {} x.doska.pik()`:                                  "",
		`doska.`:                                                      "",
		`local s = "not closed`:                                       "",
	} {
		got := ""
		if err := CheckNames(pack("main.lua", src)); err != nil {
			var e *NameError
			if !errors.As(err, &e) {
				t.Fatal(err)
			}
			got = e.Place() + " " + e.Name + " " + strings.Join(e.Near, " ")
		}
		if got != want {
			t.Errorf("%s:\n got %q\nwant %q", src, got, want)
		}
	}
	if err := CheckNames(pack("a.lua", `function doska.mine() end`, "main.lua", `doska.mine()`)); err != nil {
		t.Errorf("a name another file sets: %v", err)
	}
	// every name of the engine under doska is known
	for n := range apiNames() {
		if err := CheckNames(pack("main.lua", "local x = doska."+n)); err != nil {
			t.Error(err)
		}
	}
}
