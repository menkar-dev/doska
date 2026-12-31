package extdev

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/extension"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/luarule"
)

func with(name, text string) []extension.File {
	files := slices.DeleteFunc(Template("sample", ""), func(f extension.File) bool { return f.Name == name })
	for i := range files {
		if files[i].Name == manifestFile {
			files[i].Text = bothPoints(files[i].Text)
		}
	}
	return append(files, extension.File{Name: name, Text: text})
}

func checked(t *testing.T, files []extension.File) []Problem {
	t.Helper()
	found, err := Check(context.Background(), files)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

const manifestText = `{
  "id": "sample",
  "name": "Sample",
  "version": "0.1.0",
  "api": 1,
  "settings": [
    {"key": "one", "title": "One", "type": "text"},
    {
      "key": "two", "title": "Two",
      "type": "text"
    }
  ]
}`

// The board's editor says what `doska ext pack` says, and knows the line.
func TestCheckAnswersAsPack(t *testing.T) {
	manifest := func(old, new string) []extension.File {
		return with("manifest.json", strings.Replace(manifestText, old, new, 1))
	}
	for name, c := range map[string]struct {
		files []extension.File
		file  string
		line  int
		col   int
	}{
		"syntax":             {with("main.lua", "local x = 1\nif x then\n  x = = 2\nend"), "main.lua", 3, 7},
		"at load":            {with("main.lua", "\nfoo.bar()"), "main.lua", 2, 0},
		"another file":       {with("lib/a.lua", "\n\n}"), "lib/a.lua", 3, 1},
		"no rule":            {with("main.lua", ""), "main.lua", 0, 0},
		"loop":               {with("main.lua", "while true do end"), "main.lua", 0, 0},
		"not JSON":           {manifest(`"id": "sample",`, `"id": "sample"`), "manifest.json", 3, 3},
		"version":            {manifest(`"0.1.0"`, `"?"`), "manifest.json", 4, 3},
		"unknown key":        {manifest(`"api": 1`, "\"api\": 1,\n  \"nope\": 2"), "manifest.json", 6, 3},
		"api":                {manifest(`"api": 1`, `"api": 9`), "manifest.json", 5, 3},
		"missing":            {manifest(`"name": "Sample",`, ``), "manifest.json", 1, 1},
		"type of a setting":  {manifest("\"type\": \"text\"\n", "\"type\": \"wrong\"\n"), "manifest.json", 10, 7},
		"title of a setting": {manifest(`"title": "One"`, `"title": ""`), "manifest.json", 7, 20},
		"file name":          {with("notes.txt", "x"), "notes.txt", 0, 0},
	} {
		got := checked(t, c.files)
		if len(got) != 1 {
			t.Errorf("%s: %d problems: %v", name, len(got), got)
			continue
		}
		if p := got[0]; p.File != c.file || p.Line != c.line || p.Column != c.col {
			t.Errorf("%s: %s:%d:%d, want %s:%d:%d (%v)", name, p.File, p.Line, p.Column, c.file, c.line, c.col, p.Err)
		}
		dir := t.TempDir()
		for _, f := range c.files {
			p := filepath.Join(dir, filepath.FromSlash(f.Name))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(f.Text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := Build(dir); err == nil || i18n.ErrText(i18n.LangEN, err) != i18n.ErrText(i18n.LangEN, got[0].Err) {
			t.Errorf("%s: pack says %v, the editor %v", name, err, got[0].Err)
		}
	}
	if got := checked(t, Template("sample", `A "quoted" name`)); len(got) != 0 {
		t.Errorf("the template: %v", got)
	}
	if got := checked(t, with("tests/rule.lua", "\ntest('x', { from = 'nowhere', to = 'done', want = 'pass' })")); len(got) != 1 || got[0].File != "tests/rule.lua" || got[0].Line != 2 {
		t.Errorf("a test file: %v", got)
	}
}

func TestRunAllStops(t *testing.T) {
	done, all, err := RunAll(context.Background(), Template("sample", ""))
	if err != nil || all != 3 || len(done) != 3 || !done[0].Passed || done[0].Got.Kind != "warn" {
		t.Fatalf("the template: %v %d %v", done, all, err)
	}
	loop := with("main.lua", `doska.rule.status(function(e) while true do end end)`)
	start := time.Now()
	done, all, err = RunAll(context.Background(), loop)
	if err != nil || all != 3 || len(done) != 1 || done[0].Passed || done[0].Broken.Key != "ev.ext.time" {
		t.Errorf("a loop: %v %d %v", done, all, err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("a loop took %v", d)
	}
	if _, _, err := RunAll(context.Background(), with("tests/rule.lua", "")); err != ErrNoTests {
		t.Errorf("no tests: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if done, _, err := RunAll(ctx, Template("sample", "")); len(done) != 0 || err == nil {
		t.Errorf("cancelled: %v %v", done, err)
	}
}

// What a test file asks for is Go memory that the engine does not count: it has limits of its own.
func TestCasesAreLimited(t *testing.T) {
	const c = `local c = { from = "to_do", to = "done", want = "pass" } `
	for name, x := range map[string]struct{ lua, want string }{
		"calls without an end":  {c + `while true do test("x", c) end`, "too many cases"},
		"the error is caught":   {c + `while true do pcall(test, "x", c) end`, "too many cases"},
		"one table many times":  {`local t = {} for i = 1, 12 do t = { t, t, t, t, t, t, t, t } end test("x", { issue = { fields = t } })`, "too large"},
		"one text many times":   {`local s, t = ("x"):rep(1 << 20), {} for i = 1, 1000 do t[i] = s end test("x", { issue = { labels = t } })`, "too large"},
		"a number of blockers":  {`test("x", { from = "to_do", to = "done", want = "pass", issue = { blockers_open = 2000000000 } })`, "blockers_open"},
		"fewer blockers than 0": {`test("x", { from = "to_do", to = "done", want = "pass", issue = { blockers_open = -1 } })`, "blockers_open"},
	} {
		_, _, err := RunAll(context.Background(), with("tests/rule.lua", x.lua))
		if err == nil || !strings.Contains(err.Error(), x.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	many := with("tests/rule.lua", c+`for i = 1, 300 do test("x", c) end`)
	many = append(many, extension.File{Name: "tests/more.lua", Text: c + `for i = 1, 300 do test("x", c) end`})
	if _, _, err := RunAll(context.Background(), many); !errors.Is(err, luarule.ErrCalls) {
		t.Errorf("two files together: %v", err)
	}
	if found, err := Check(context.Background(), many); err != nil || len(found) != 1 || !errors.Is(found[0].Err, luarule.ErrCalls) {
		t.Errorf("two files together, checked: %v %v", found, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Check(ctx, many); err == nil {
		t.Error("a check goes on after its time")
	}
}

// What the editor offers is what the description and the engine have: neither more nor less.
func TestEditorDataFollowsDescriptionAndEngine(t *testing.T) {
	d := luaapi.ForEditor()
	names := func(class string, tests bool) []string {
		var out []string
		for _, x := range d.Classes[class] {
			if x.Tests == tests && !x.Rules {
				out = append(out, x.Name)
			}
		}
		slices.Sort(out)
		return out
	}
	for _, c := range luaapi.All() {
		if len(d.Classes[c.Name]) != len(c.Fields) {
			t.Errorf("%s: %d fields, the description has %d", c.Name, len(d.Classes[c.Name]), len(c.Fields))
			continue
		}
		for i, f := range c.Fields {
			if x := d.Classes[c.Name][i]; x.Name != f.Name || x.Type != f.Type || x.Doc != f.Doc || x.Optional != f.Optional || x.Values != f.Values {
				t.Errorf("%s.%s: %+v", c.Name, f.Name, x)
			}
			if elem, _, _ := strings.Cut(strings.TrimSuffix(f.Type, "[]"), "|"); strings.HasPrefix(elem, "doska.") && d.Classes[elem] == nil {
				t.Errorf("%s.%s: no class %s", c.Name, f.Name, elem)
			}
			if v := f.Values; v != "" && v != luaapi.ValuesStatus && v != luaapi.ValuesLabel && d.Values[v] == nil {
				t.Errorf("%s.%s: no values %s", c.Name, f.Name, v)
			}
		}
	}

	// the engine lists its own tables: inside a rule for doska, in a test file for the rest
	lib := with("main.lua", `local out = {}
for k, v in pairs(doska) do out[#out + 1] = k if type(v) == "table" then for n in pairs(v) do out[#out + 1] = k .. "." .. n end end end
table.sort(out)
doska.rule.status(function() return doska.warn(table.concat(out, " ")) end)`)
	b, err := BuildFiles(lib)
	if err != nil {
		t.Fatal(err)
	}
	v, err := b.Program.Run(nil, map[string]any{}, luarule.Limits{Time: time.Second, Memory: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	want := names("doska", false)
	for _, n := range names("doska.rule", false) {
		want = append(want, "rule."+n)
	}
	slices.Sort(want)
	if v.Text != strings.Join(want, " ") {
		t.Errorf("doska in the engine: %s\nin the editor: %s", v.Text, strings.Join(want, " "))
	}

	calls, err := luarule.Record(luarule.File{Name: "g.lua", Source: []byte(`for k, v in pairs(_G) do
  if k ~= "_G" and k ~= "test" and k ~= "board" then
    test(k)
    if type(v) == "table" then for n in pairs(v) do test(k .. "." .. n) end end
  end
end`)}, []string{"test", "board"}, testLimits)
	if err != nil {
		t.Fatal(err)
	}
	var engine []string
	for _, c := range calls {
		engine = append(engine, c.Args[0].(string))
	}
	slices.Sort(engine)
	var ours []string
	for _, n := range names("", false) {
		if n == "doska" {
			continue
		}
		ours = append(ours, n)
		for _, m := range names(n, false) {
			ours = append(ours, n+"."+m)
		}
	}
	slices.Sort(ours)
	if !slices.Equal(engine, ours) {
		t.Errorf("the library of the engine: %v\nof the editor: %v", engine, ours)
	}
	if got := strings.Join(names("", true), " "); got != "board test" {
		t.Errorf("functions of the tests: %s", got)
	}
}
