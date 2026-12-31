package extdev

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/extension"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/luarule"
	"github.com/menkar-dev/doska/internal/workflow"
)

const examples = "../../examples/extensions"

var update = flag.Bool("update", false, "write the committed doska.lua anew")

func put(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func run(args ...string) (int, string) {
	var out bytes.Buffer
	code := Main(args, &out, &out)
	return code, out.String()
}

func newExt(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "My Rule")
	if code, out := run("new", dir); code != exitOK {
		t.Fatal(out)
	}
	raw, err := os.ReadFile(filepath.Join(dir, manifestFile))
	if err != nil {
		t.Fatal(err)
	}
	put(t, dir, manifestFile, bothPoints(string(raw)))
	return dir
}

// bothPoints: a test may put a rule in the earlier form into the template.
func bothPoints(manifest string) string {
	return strings.Replace(manifest, `["validate"]`, `["validate", "rule.status"]`, 1)
}

func TestExamples(t *testing.T) {
	for _, name := range []string{"tests-first", "estimate-to-start"} {
		if code, out := run("test", filepath.Join(examples, name)); code != exitOK {
			t.Errorf("%s:\n%s", name, out)
		}
	}
}

func TestNewTestPack(t *testing.T) {
	dir := newExt(t)
	if code, out := run("test", dir); code != exitOK || out != "ok: 3 passed\n" {
		t.Fatalf("%d %s", code, out)
	}
	a, b := filepath.Join(t.TempDir(), "a.zip"), filepath.Join(t.TempDir(), "b.zip")
	// the time of a file and what is the author's own change nothing
	put(t, dir, "tests/more.lua", "")
	put(t, dir, "old.zip", "x")
	put(t, dir, ".git/config", "x")
	for _, f := range []string{a, b} {
		if code, out := run("pack", "-o", f, dir); code != exitOK {
			t.Fatal(out)
		}
		put(t, dir, "main.lua", template("x", "")[1].text)
	}
	first, _ := os.ReadFile(a)
	second, _ := os.ReadFile(b)
	if !bytes.Equal(first, second) {
		t.Error("the same files gave other bytes")
	}
	z, err := zip.NewReader(bytes.NewReader(first), int64(len(first)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range z.File {
		names = append(names, f.Name)
	}
	if !slices.Equal(names, []string{"main.lua", "manifest.json"}) {
		t.Errorf("packed: %v", names)
	}
}

func TestNewOverwritesNothing(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "main.lua", "mine")
	if code, out := run("new", dir); code != exitError || !strings.Contains(out, "is not empty") {
		t.Errorf("%d %s", code, out)
	}
	if code, _ := run("new", filepath.Join(dir, "main.lua")); code != exitError {
		t.Error("a file was taken for a folder")
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "main.lua")); string(got) != "mine" {
		t.Error("written over")
	}
	empty := filepath.Join(t.TempDir(), "empty-one")
	os.Mkdir(empty, 0o755)
	if code, out := run("new", empty); code != exitOK {
		t.Error(out)
	}
}

func TestPackRefusesWhatTheBoardWould(t *testing.T) {
	for name, c := range map[string]struct{ file, text, want string }{
		"a stray file":   {"notes.txt", "x", "not allowed: notes.txt"},
		"deep":           {"a/b/c.lua", "", "not allowed"},
		"a broken rule":  {"main.lua", "retur", "main.lua:1"},
		"no rule":        {"main.lua", "", "registers no rule"},
		"an unknown key": {"manifest.json", `{"id":"ab","name":"n","version":"1","api":1,"setings":1}`, "unknown key setings"},
		"a newer API":    {"manifest.json", `{"id":"ab","name":"n","version":"1","api":2}`, "needs API 2"},
		"too large":      {"big.lua", strings.Repeat(" ", 2<<20), "larger than"},
	} {
		dir := newExt(t)
		put(t, dir, c.file, c.text)
		out := filepath.Join(t.TempDir(), "p.zip")
		if code, got := run("pack", "-o", out, dir); code != exitError || !strings.Contains(got, c.want) {
			t.Errorf("%s: %d %s", name, code, got)
		}
		if _, err := os.Stat(out); err == nil {
			t.Errorf("%s: written anyway", name)
		}
	}
	dir := newExt(t)
	if code, _ := run("pack", "-o", filepath.Join(dir, "main.lua"), dir); code != exitError {
		t.Error("-o wrote over a source")
	}
}

func TestFailureNamesFileAndLine(t *testing.T) {
	for name, c := range map[string]struct{ file, text, want string }{
		"wrong answer":     {"tests/x.lua", "\ntest(\"n\", {\n  from = \"to_do\",\n  to = \"in_progress\",\n  want = \"warn\",\n})", "tests/x.lua:2: FAIL n: want warn, got pass"},
		"typo":             {"tests/x.lua", `test("n", {from="to_do", to="done", want="pass", issue={titel="x"}})`, `tests/x.lua:1: case.issue has no field "titel"`},
		"deep typo":        {"tests/x.lua", `test("n", {from="to_do", to="done", want="pass", issue={pulls={{test="x"}}}})`, `case.issue.pulls[1] has no field "test"`},
		"wrong type":       {"tests/x.lua", `test("n", {from="to_do", to="done", want="pass", issue={estimate="3"}})`, "case.issue.estimate must be integer"},
		"new: key":         {"tests/x.lua", `test("n", {from="", to="to_do", want="pass", issue={key="DEMO-9"}})`, "case.issue.key: a new issue has none"},
		"new: fields":      {"tests/x.lua", `test("n", {from="", to="to_do", want="pass", issue={fields={cf_x=1}}})`, "case.issue.fields: a new issue has none"},
		"new: checklists":  {"tests/x.lua", `test("n", {from="", to="to_do", want="pass", issue={checklists={}}})`, "case.issue.checklists: a new issue has none"},
		"new: branches":    {"tests/x.lua", `test("n", {from="", to="to_do", want="pass", issue={branches={"b"}}})`, "case.issue.branches: a new issue has none"},
		"new: pulls":       {"tests/x.lua", `test("n", {from="", to="to_do", want="pass", issue={pulls={{}}}})`, "tests/x.lua:1: case.issue.pulls: a new issue has none"},
		"unknown type":     {"tests/x.lua", `test("n", {from="to_do", to="done", want="pass", issue={type="feature"}})`, "feature"},
		"no statuses":      {"tests/x.lua", `board { statuses = {} }`, "tests/x.lua:1: statuses is empty"},
		"wrong want":       {"tests/x.lua", `test("n", {from="to_do", to="done", want="refused"})`, "case.want must be"},
		"no status":        {"tests/x.lua", `test("n", {from="to_do", to="shipped", want="pass"})`, `no status "shipped"`},
		"through a helper": {"tests/x.lua", "local function t(want)\n  test(\"n\", {from=\"to_do\", to=\"done\", want=want})\nend\n\nt(\"pass\")", "tests/x.lua:5: FAIL"},
		"lua fault":        {"tests/x.lua", "local x\nx.y = 1", "tests/x.lua:2:"},
		"endless":          {"tests/x.lua", "while true do end", "tests/x.lua: it did not finish"},
		"rule fault":       {"main.lua", "doska.rule.status(function(e)\n  return e.nothing.x\nend)", "main.lua:2:"},
		"unknown setting":  {"tests/x.lua", `test("n", {from="to_do", to="done", want="pass", settings={require_asignee=true}})`, "tests/x.lua:1: case.settings.require_asignee: the manifest has no such setting"},
		"setting type":     {"tests/x.lua", `test("n", {from="to_do", to="done", want="pass", settings={require_assignee="yes"}})`, "case.settings.require_assignee: not a value of a boolean setting"},
		"manifest setting": {"manifest.json", `{"id":"ab","name":"n","version":"1","api":1,"settings":[{"key":"a","title":"A","type":"date"}]}`, "setting a: the type is one of"},
		"rule endless":     {"main.lua", "doska.rule.status(function(e) while true do end end)", "got broken \"it did not finish within 50 ms"},
	} {
		dir := newExt(t)
		put(t, dir, c.file, c.text)
		if code, got := run("test", dir); code != exitError || !strings.Contains(got, c.want) {
			t.Errorf("%s: %d %s", name, code, got)
		}
	}
}

// The type of a case is read as the board reads one, and the key follows the project of the issue.
func TestTypeAndKeyOfACase(t *testing.T) {
	dir := newExt(t)
	put(t, dir, "main.lua", "doska.rule.status(function(e) return doska.refuse(e.issue.type .. \" \" .. e.issue.key) end)")
	put(t, dir, "tests/rule.lua", `test("n", { from = "to_do", to = "done", want = "refuse", text = "bug ZOO-1", issue = { type = "Bug", project = "ZOO" } })
test("n", { from = "to_do", to = "done", want = "refuse", text = "task DEMO-1", issue = { type = "" } })
test("n", { from = "to_do", to = "done", want = "refuse", text = "subtask ZOO-7", issue = { type = "sub-task", key = "ZOO-7" } })`)
	if code, out := run("test", dir); code != exitOK {
		t.Error(out)
	}
	class, _ := luaapi.Find("doska.Issue")
	for _, f := range class.Fields {
		for _, typ := range issue.TaskTypes {
			if f.Name == "type" && !regexp.MustCompile(`\b`+typ.Key+`\b`).MatchString(f.Doc) {
				t.Errorf("the description of type has no %s", typ.Key)
			}
		}
	}
	for _, file := range []string{"../../docs/extensions.md", "../../docs/extensions.ru.md"} {
		raw, _ := os.ReadFile(file)
		for _, typ := range issue.TaskTypes {
			if !regexp.MustCompile("(?m)^\\| `type` \\|.*`" + typ.Key + "`").Match(raw) {
				t.Errorf("%s: no type %s", file, typ.Key)
			}
		}
	}
}

func TestNextHintQuotesAPathWithSpaces(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "My Rule")
	if _, out := run("new", dir); !strings.Contains(out, `doska ext test "`+dir+`"`) {
		t.Error(out)
	}
}

func TestPackTakesTheNameAfterTheFolderToo(t *testing.T) {
	dir, f := newExt(t), filepath.Join(t.TempDir(), "p.zip")
	if code, out := run("pack", dir, "-o", f); code != exitOK {
		t.Fatalf("%d %s", code, out)
	}
	if _, err := os.Stat(f); err != nil {
		t.Error(err)
	}
}

func TestPackLeavesOutTestsOfAnyCase(t *testing.T) {
	dir := newExt(t)
	for _, d := range []string{"tests", "types"} {
		if err := os.Rename(filepath.Join(dir, d), filepath.Join(dir, strings.ToUpper(d[:1])+d[1:])); err != nil {
			t.Fatal(err)
		}
	}
	if code, out := run("pack", "-o", filepath.Join(t.TempDir(), "p.zip"), dir); code != exitOK || !strings.Contains(out, "2 files") {
		t.Error(out)
	}
}

func TestOwnBoard(t *testing.T) {
	dir := newExt(t)
	put(t, dir, "tests/rule.lua", `board { project = "ZOO", statuses = { { key = "new", category = "backlog" }, { key = "out", category = "done" } } }
test("n", { from = "new", to = "out", want = "warn", text = "assigned to ZOO-1" })`)
	if code, out := run("test", dir); code != exitOK {
		t.Error(out)
	}
}

type capture struct {
	issue.RuleSession
	event map[string]any
}

func (c *capture) Ask(e *issue.RuleEvent) (_ []issue.RuleAnswer, err error) {
	c.event, err = e.Facts()
	return nil, err
}

// The event the board builds holds what the description says, and nothing else.
func TestEventMatchesTheDescription(t *testing.T) {
	c := &Case{Board: &Board{Project: "DEMO", Statuses: StandardStatuses}, From: "to_do", To: "done", Issue: map[string]any{
		"estimate": int64(1), "estimate_hours": 1.5, "value": int64(2), "labels": []any{"a"}, "branches": []any{"b"},
		"fields": map[string]any{"cf_x": "y"}, "pulls": []any{map[string]any{}},
		"checklists": map[string]any{"dor": []any{map[string]any{"text": "a"}}, "dod": []any{map[string]any{"text": "b"}}},
	}}
	f, change, err := c.facts()
	if err != nil {
		t.Fatal(err)
	}
	change.From, change.To = c.Board.status(c.From), c.Board.status(c.To)
	got := &capture{}
	if _, err := issue.Ask(context.Background(), f, got, change); err != nil {
		t.Fatal(err)
	}
	var match func(v any, typ, at string)
	match = func(v any, typ, at string) {
		if elem, ok := strings.CutSuffix(typ, "[]"); ok {
			list, ok := v.([]any)
			if !ok || len(list) == 0 {
				t.Errorf("%s: %#v is not a filled list", at, v)
				return
			}
			match(list[0], elem, at+"[1]")
			return
		}
		class, ok := luaapi.Find(typ)
		if !ok {
			want := map[string]string{"string": "string", "boolean": "bool", "integer": "int", "number": "float64",
				"table<string, any>": "map[string]interface {}"}[typ]
			if strings.HasPrefix(typ, `"`) {
				want = "string"
			}
			if fmt.Sprintf("%T", v) != want {
				t.Errorf("%s: %T, described as %s", at, v, typ)
			}
			return
		}
		m, _ := v.(map[string]any)
		for _, f := range class.Fields {
			if x, ok := m[f.Name]; ok {
				match(x, f.Type, at+"."+f.Name)
			} else {
				t.Errorf("%s.%s is described and not given", at, f.Name)
			}
		}
		for k := range m {
			if !slices.ContainsFunc(class.Fields, func(f luaapi.Field) bool { return f.Name == k }) {
				t.Errorf("%s.%s is given and not described", at, k)
			}
		}
	}
	match(got.event, "doska.Event", "event")
}

func TestStandardStatuses(t *testing.T) {
	raw, err := os.ReadFile("../store/standard_workflow.json")
	if err != nil {
		t.Fatal(err)
	}
	var w struct{ Statuses []workflow.WStatus }
	if err := json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	short := func(list []workflow.WStatus) (out []string) {
		for _, s := range list {
			out = append(out, s.Key+" "+s.Label+" "+s.Category)
		}
		return out
	}
	if !slices.Equal(short(w.Statuses), short(StandardStatuses)) {
		t.Errorf("%v\n%v", short(w.Statuses), short(StandardStatuses))
	}
}

func TestCommittedStub(t *testing.T) {
	file := filepath.Join(examples, "types", "doska.lua")
	if *update {
		put(t, ".", file, luaapi.Stub())
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ReplaceAll(string(got), "\r\n", "\n") != luaapi.Stub() {
		t.Errorf("%s differs from the description of the API: go test ./internal/extdev -run Stub -update", file)
	}
}

// Every function of the description is there for a rule, under doska.
func TestBindingFollowsTheDescription(t *testing.T) {
	var want []string
	want = append(want, luaapi.Settings.Name)
	for _, p := range luaapi.Points {
		want = append(want, p.Register)
	}
	for _, a := range luaapi.Answers {
		want = append(want, a.Name)
	}
	for _, h := range luaapi.Helpers {
		want = append(want, h.Name)
	}
	for _, f := range luaapi.Reads {
		want = append(want, f.Name)
	}
	slices.Sort(want)
	dir := newExt(t)
	put(t, dir, "main.lua", `local names = {}
for k, v in pairs(doska) do
  if type(v) == "table" and k ~= "settings" then for n in pairs(v) do names[#names + 1] = k .. "." .. n end else names[#names + 1] = k end
end
table.sort(names)
doska.rule.status(function() return doska.refuse(table.concat(names, " ")) end)`)
	put(t, dir, "tests/rule.lua", `test("n", { from = "to_do", to = "done", want = "refuse", text = "`+strings.Join(want, " ")+`" })`)
	if code, out := run("test", dir); code != exitOK {
		t.Error(out)
	}
}

// The tables of the docs name the same fields and types as the description of the API, in both languages.
func TestDocsFollowTheDescription(t *testing.T) {
	heading := regexp.MustCompile("^####? `(doska\\.[A-Za-z]+)`$")
	row := regexp.MustCompile("^\\| `([a-z_]+\\??)` \\| `((?:[^`\\\\]|\\\\.)*)` \\|")
	described := slices.Concat(luaapi.Classes, luaapi.TableClasses, luaapi.TestClasses, luaapi.ReadClasses(), []luaapi.Class{luaapi.BoardIssueClass()})
	for _, file := range []string{"../../docs/extensions.md", "../../docs/extensions.ru.md"} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		got, class := map[string][]string{}, ""
		for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
			if m := heading.FindStringSubmatch(line); m != nil {
				class = m[1]
			} else if strings.HasPrefix(line, "#") {
				class = ""
			} else if m := row.FindStringSubmatch(line); m != nil && class != "" {
				got[class] = append(got[class], m[1]+" "+strings.ReplaceAll(m[2], `\|`, "|"))
			}
		}
		for _, c := range described {
			var want []string
			for _, f := range c.Fields {
				name := f.Name
				if f.Optional {
					name += "?"
				}
				want = append(want, name+" "+f.Type)
			}
			if !slices.Equal(got[c.Name], want) {
				t.Errorf("%s, %s:\n has %q\nwant %q", file, c.Name, got[c.Name], want)
			}
		}
		for _, limit := range []string{
			fmt.Sprint(extension.CallTime.Milliseconds()), fmt.Sprint(extension.WriteTime.Milliseconds()),
			fmt.Sprint(extension.CallMemory >> 20), fmt.Sprint(extension.MaxSource >> 10),
			fmt.Sprint(extension.MaxFiles), fmt.Sprint(luarule.MaxText), fmt.Sprint(luaapi.MaxReads), fmt.Sprint(luaapi.MaxFound), fmt.Sprint(extension.MaxFails),
		} {
			if !regexp.MustCompile(`\| ` + limit + `( \S+)? \|`).Match(raw) {
				t.Errorf("%s: no limit %s in the table", file, limit)
			}
		}
	}
}
