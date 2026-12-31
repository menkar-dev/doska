package extdev

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/extension"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/luarule"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Trial is a package asked about one event of the board. Nothing of it is kept.
type Trial struct {
	Answer Answer
	Broken i18n.M // why there was no answer
	Took   time.Duration
	Event  map[string]any // what the rule was given; of several events, of the one whose answer counts
	// Test is a file for tests/ with the same change of a made-up issue; "" when it cannot be written.
	Test string
	// Differs: with names and texts replaced the rule answers otherwise.
	Differs bool
}

// IDOf is the id the manifest names, "" when it cannot be read.
func IDOf(files []extension.File) string {
	var m struct{ ID string }
	for _, f := range files {
		if f.Name == manifestFile {
			json.Unmarshal([]byte(f.Text), &m)
		}
	}
	return m.ID
}

// ErrNoRule: nothing in the package is asked about the change.
var ErrNoRule = errors.New("no rule is asked about this change")

// Try asks the rules of the files about the events of one change, with what the project has filled in of its settings.
func Try(files []extension.File, events []*issue.RuleEvent, stored map[string]any, types ...string) (*Trial, error) {
	b, err := BuildFiles(files, types...)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(events, func(e *issue.RuleEvent) bool { return b.Package.Rules.Asks(e.Name) }) {
		return nil, ErrNoRule
	}
	project := events[0].Project()
	values, missing := extension.Effective(b.Package.Settings, stored)
	out := &luarule.Output{}
	g := &extension.Registry{Trial: true, Print: out}
	g.Set([]*extension.Rule{{ID: b.Package.ID, Name: b.Package.Name, Rules: b.Package.Rules, Program: b.Program,
		Projects: map[string]bool{project: false}, Settings: map[string]map[string]any{project: values}, Missing: map[string]string{project: missing}}})
	session := g.Begin()
	session.Preview()
	at := time.Now()
	t := &Trial{Answer: Answer{Kind: issue.RulePass}}
	var all []issue.RuleAnswer
	about := events[len(events)-1]
	for _, e := range events {
		got, err := session.Ask(e)
		if err != nil {
			return nil, err
		}
		// the event whose answer counts
		if next, _ := together(append(all, got...)); len(got) > 0 && next.Kind != t.Answer.Kind {
			about = e
		}
		all = append(all, got...)
		t.Answer, t.Broken = together(all)
	}
	t.Took, t.Answer.Printed = time.Since(at), out.String()
	if t.Event, err = about.Facts(); err != nil {
		return nil, err
	}
	t.Test, t.Differs = asTest(b, t.Event, stored, t.Answer.Kind)
	return t, nil
}

// asTest writes the event as a case, then takes the answer expected from a run of that very case: a text the rule makes
// out of the title is then made out of the replaced one.
func asTest(b *Built, event, stored map[string]any, kind string) (text string, differs bool) {
	w := &caseWriter{people: map[string]string{"": ""}}
	body := w.body(event, stored, b.Package.Settings)
	const name = "tests/trial.lua"
	write := func(want string) string { return body + want + "})\n" }
	cases, err := casesOf(luarule.File{Name: name, Source: []byte(write("  want = \"pass\",\n"))})
	if err != nil || len(cases) != 1 {
		return "", false
	}
	if kind == issue.RuleBroken {
		return write("  want = \"pass\", -- the rule broke here: say what it should answer\n"), false
	}
	got, _, err := askRule(b, cases[0])
	if err != nil {
		return "", false
	}
	if got.Kind == issue.RuleBroken {
		return write("  want = " + quote(kind) + ",\n"), true
	}
	want := "  want = " + quote(got.Kind) + ",\n"
	if got.Text != "" {
		want += "  text = " + quote(got.Text) + ",\n"
	}
	return write(want), got.Kind != kind
}

// caseWriter lets through only what is a word of the board: types, priorities, labels, statuses, dates and numbers.
// Names and texts are replaced, the same name by the same one, so that a comparison of two people still holds.
type caseWriter struct {
	b      strings.Builder
	people map[string]string
	kept   map[string]bool // texts that may stand in a setting
}

var madeUpPeople = []string{"alex", "sam", "kim"}

func (w *caseWriter) person(name string) string {
	if _, ok := w.people[name]; !ok {
		w.people[name] = madeUpPeople[(len(w.people)-1)%len(madeUpPeople)]
	}
	return w.people[name]
}

func text(m map[string]any, key string) string { s, _ := m[key].(string); return s }

func (w *caseWriter) body(event, stored map[string]any, settings []extension.Setting) string {
	iss, _ := event["issue"].(map[string]any)
	from, _ := event["from"].(map[string]any)
	to, _ := event["to"].(map[string]any)
	who := w.person(text(event, "who"))
	w.kept = map[string]bool{"": true}
	for _, s := range StandardStatuses {
		w.kept[s.Key] = true
	}
	for _, list := range luaapi.ValueSets {
		for _, v := range list {
			w.kept[v] = true
		}
	}
	w.b.WriteString("-- Made from a trial on an issue. Names and texts are replaced.\n")
	if !standard(from) || !standard(to) {
		w.b.WriteString("board {\n  statuses = {\n")
		for _, s := range []map[string]any{from, to} {
			if text(s, "key") == "" {
				continue
			}
			fmt.Fprintf(&w.b, "    { key = %s, label = %s, category = %s },\n", quote(text(s, "key")), quote(text(s, "label")), quote(text(s, "category")))
		}
		w.b.WriteString("  },\n}\n\n")
	}
	fmt.Fprintf(&w.b, "test(%s, {\n", quote("a trial: "+cmp.Or(text(from, "key"), "new")+" to "+text(to, "key")))
	if name := text(event, "event"); name != "" && name != luaapi.EventStatus {
		fmt.Fprintf(&w.b, "  event = %s,\n", quote(name))
	}
	w.b.WriteString("  issue = {\n")
	w.kept[text(from, "key")], w.kept[text(to, "key")] = true, true
	w.issue(iss, text(from, "key") == "")
	fmt.Fprintf(&w.b, "  },\n  from = %s,\n  to = %s,\n  who = %s,\n", quote(text(from, "key")), quote(text(to, "key")), quote(who))
	w.settings(stored, settings)
	return w.b.String()
}

func standard(s map[string]any) bool {
	return text(s, "key") == "" || slices.Contains(StandardStatuses, workflow.WStatus{Key: text(s, "key"), Label: text(s, "label"), Category: text(s, "category")})
}

func (w *caseWriter) field(name, value string) { fmt.Fprintf(&w.b, "    %s = %s,\n", name, value) }

func (w *caseWriter) issue(m map[string]any, created bool) {
	m = maps.Clone(m)
	for name, instead := range map[string]string{"title": "Made-up title", "description": "Made-up description",
		"sprint": "Sprint 1", "fix_version": "1.0"} {
		if text(m, name) != "" {
			m[name] = instead
		}
	}
	m["assignee"] = w.person(text(m, "assignee"))
	for _, name := range []string{"type", "title", "description", "priority", "assignee", "due", "start_date", "sprint", "fix_version"} {
		if s := text(m, name); s != "" {
			w.field(name, quote(s))
			w.kept[s] = true
		}
	}
	for _, name := range []string{"estimate", "estimate_hours", "value"} {
		if s, ok := number(m[name]); ok {
			w.field(name, s)
		}
	}
	if n, _ := m["blockers_open"].(int); n > 0 {
		w.field("blockers_open", strconv.Itoa(min(n, maxBlockers)))
	}
	if text(m, "parent") != "" {
		w.field("parent", `"DEMO-100"`)
	}
	list := func(name string, one func(i int, v any) string) {
		if items, _ := m[name].([]any); len(items) > 0 {
			w.field(name, "{ "+joined(items, one)+" }")
		}
	}
	list("labels", func(_ int, v any) string {
		s, _ := v.(string)
		w.kept[s] = true
		return quote(s)
	})
	if created {
		return // a new issue has no other fields
	}
	branches := map[string]string{"": ""}
	branch := func(name string) string {
		if _, ok := branches[name]; !ok {
			branches[name] = fmt.Sprintf("branch-%d", len(branches))
		}
		return quote(branches[name])
	}
	if n, _ := m["subtasks_open"].(int); n > 0 {
		w.field("subtasks_open", strconv.Itoa(n))
	}
	list("branches", func(_ int, v any) string { s, _ := v.(string); return branch(s) })
	list("pulls", func(_ int, v any) string {
		p, _ := v.(map[string]any)
		n, _ := number(p["number"])
		return fmt.Sprintf("{ number = %s, title = \"Made-up title\", state = %s, tests = %s, branch = %s }", n,
			quote(text(p, "state")), quote(text(p, "tests")), branch(text(p, "branch")))
	})
	var lists []string
	checks, _ := m["checklists"].(map[string]any)
	for _, name := range []string{"dor", "dod"} {
		if items, _ := checks[name].([]any); len(items) > 0 {
			lists = append(lists, name+" = { "+joined(items, func(i int, v any) string {
				c, _ := v.(map[string]any)
				return fmt.Sprintf("{ text = \"Item %d\", required = %t, done = %t }", i+1, c["required"] == true, c["done"] == true)
			})+" }")
		}
	}
	if len(lists) > 0 {
		w.field("checklists", "{ "+strings.Join(lists, ", ")+" }")
	}
	var fields []string
	custom, _ := m["fields"].(map[string]any)
	for _, k := range slices.Sorted(maps.Keys(custom)) {
		if s, ok := w.value(custom[k], false); ok {
			fields = append(fields, "["+quote(k)+"] = "+s)
		}
	}
	if len(fields) > 0 {
		w.field("fields", "{ "+strings.Join(fields, ", ")+" }")
	}
}

// value of a custom field or a setting. In a setting a text stays when it is a word of the board or a person met before.
func (w *caseWriter) value(v any, setting bool) (string, bool) {
	switch x := v.(type) {
	case bool:
		return strconv.FormatBool(x), true
	case string:
		if name, ok := w.people[x]; ok {
			return quote(name), true
		}
		if x == "" || setting && w.kept[x] {
			return quote(x), true
		}
		return `"text"`, true
	case []any:
		return "{ " + joined(x, func(_ int, v any) string {
			s, ok := w.value(v, setting)
			if !ok {
				return `"text"`
			}
			return s
		}) + " }", true
	}
	return number(v)
}

func (w *caseWriter) settings(stored map[string]any, settings []extension.Setting) {
	var out []string
	for _, s := range settings {
		given, ok := stored[s.Key]
		if !ok {
			continue
		}
		v, ok := s.Value(given)
		if !ok {
			continue
		}
		if s.Type == luaapi.SettingChoice {
			w.kept[fmt.Sprint(v)] = true // the author's own word
		}
		if text, ok := w.value(v, true); ok {
			out = append(out, s.Key+" = "+text)
		}
	}
	if len(out) > 0 {
		fmt.Fprintf(&w.b, "  settings = { %s },\n", strings.Join(out, ", "))
	}
}

func joined(items []any, one func(int, any) string) string {
	out := make([]string, len(items))
	for i, v := range items {
		out[i] = one(i, v)
	}
	return strings.Join(out, ", ")
}

func number(v any) (string, bool) {
	switch x := v.(type) {
	case int:
		return strconv.Itoa(x), true
	case int64:
		return strconv.FormatInt(x, 10), true
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64), true
	}
	return "", false
}

var control = regexp.MustCompile(`[\x00-\x1f\x7f]`)

// quote writes a text as Lua does.
func quote(s string) string {
	s = strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
	return `"` + control.ReplaceAllStringFunc(s, func(c string) string { return fmt.Sprintf(`\%03d`, c[0]) }) + `"`
}
