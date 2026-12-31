package extension

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/luarule"
	"github.com/menkar-dev/doska/internal/workflow"
)

// made is the board of a test; it counts what is read.
type made struct {
	issue.RuleFacts
	tags   []string
	git    issue.RuleGit
	family issue.RuleFamily
	lists  map[string][]issue.ChecklistItemState
	reads  int
}

func (m *made) Tags(context.Context, int64) ([]string, error) { m.reads++; return m.tags, nil }
func (m *made) RuleGit(context.Context, int64, string) (issue.RuleGit, error) {
	m.reads++
	return m.git, nil
}
func (m *made) RuleFamily(context.Context, int64, *int64, string) (issue.RuleFamily, error) {
	m.reads++
	return m.family, nil
}
func (m *made) RuleBoard() issue.RuleBoard                             { return issue.RuleBoard{Today: "2030-01-02"} }
func (m *made) CustomFields(context.Context) ([]issue.FieldDef, error) { return nil, nil }
func (m *made) ChecklistItems(_ context.Context, _, field string) ([]issue.ChecklistItemState, error) {
	return m.lists[field], nil
}

const checkManifest = `{"id":"demo","name":"Demo","version":"1","api":1,"points":["validate","rule.status"],"settings":[
	{"key":"status","title":"Status","type":"text","default":"qa"},
	{"key":"empty","title":"Empty","type":"text"},
	{"key":"mode","title":"Mode","type":"choice","options":["warn","refuse","pass"],"default":"warn"},
	{"key":"other","title":"Other","type":"choice","options":["a","b"]},
	{"key":"limit","title":"Limit","type":"number","default":3},
	{"key":"on","title":"On","type":"boolean","default":true}]}`

func compiled(t *testing.T, src string) (*Package, *luarule.Program, error) {
	t.Helper()
	p, err := Read(pack(t, entry{name: "manifest.json", text: checkManifest}, entry{name: "main.lua", text: src}))
	if err != nil {
		t.Fatal(err)
	}
	prog, err := p.Compile()
	return p, prog, err
}

func sessionOf(t *testing.T, src string, given map[string]any) issue.RuleSession {
	t.Helper()
	p, prog, err := compiled(t, src)
	if err != nil {
		t.Fatal(err)
	}
	// the way of a package through the store
	rules, ok := ReadStored(p.Rules.Stored())
	if !ok || rules.Stored() != p.Rules.Stored() {
		t.Fatalf("stored %+v, read %+v", p.Rules, rules)
	}
	values, _ := Effective(p.Settings, given)
	r := &Rule{ID: "demo", Name: "Demo", Rules: rules, Projects: map[string]bool{"infra": false}, Settings: map[string]map[string]any{"infra": values}}
	if rules.NeedsScript() {
		r.Program = prog
	}
	g := &Registry{}
	g.Set([]*Rule{r})
	return g.Begin()
}

func change() issue.Change {
	return issue.Change{Event: "status", Task: 1, Who: "alex", By: "person",
		State: &issue.State{Key: "INFRA-1", Title: "Fix it", Type: "task", Project: "infra", Priority: 2},
		From:  &workflow.WStatus{Key: "review", Label: "Code Review", Category: "active"},
		To:    &workflow.WStatus{Key: "qa", Label: "Testing", Category: "active"}}
}

func answers(t *testing.T, s issue.RuleSession, m *made, c issue.Change) string {
	t.Helper()
	got, err := issue.Ask(context.Background(), m, s, c)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, a := range got {
		out = append(out, a.Kind+" "+a.Text+a.Reason.Key)
	}
	return strings.Join(out, " | ")
}

func TestTableWords(t *testing.T) {
	five := 5
	hours := 1.5
	pull := func(state, tests string) issue.RuleGit {
		p := &issue.GitPullRow{}
		p.Number, p.State, p.Tests = 7, state, tests
		return issue.RuleGit{Project: "infra", Pulls: []*issue.GitPullRow{p}}
	}
	item := func(done bool) map[string][]issue.ChecklistItemState {
		return map[string][]issue.ChecklistItemState{issue.FieldDoD: {{Text: "Docs", Required: true, Done: done}, {Text: "Extra"}}}
	}
	for _, x := range []struct {
		words string
		set   func(*made, *issue.Change)
		given map[string]any
		want  string
	}{
		{words: `stop = true`, want: "refuse no"},
		{words: `stop = true, answer = "warn"`, want: "warn no"},
		{words: `stop = true, answer = "@settings.mode"`, want: "warn no"},
		{words: `stop = true, answer = "@settings.mode"`, given: map[string]any{"mode": "pass"}},
		{words: `stop = true, from = "review", to = "qa"`, want: "refuse no"},
		{words: `stop = true, from = { "review", { category = "active" } }`, want: "refuse no"},
		{words: `stop = true, from = { category = { "done", "backlog" } }`},
		{words: `stop = true, from = { category = "backlog" }`, set: func(_ *made, c *issue.Change) { c.From = nil }, want: "refuse no"},
		{words: `stop = true, to = "@settings.status"`, want: "refuse no"},
		{words: `stop = true, to = "@settings.empty"`},
		{words: `stop = true, type = { "bug", "task" }, priority = "P2"`, want: "refuse no"},
		{words: `stop = true, type = "bug"`},
		{words: `stop = true, label = "ui"`, set: func(m *made, _ *issue.Change) { m.tags = []string{"api", "ui"} }, want: "refuse no"},
		{words: `stop = true, label = "ui"`},
		{words: `stop = true, assignee = "@who"`, set: func(_ *made, c *issue.Change) { c.State.Assignee = "alex" }, want: "refuse no"},
		{words: `stop = true, assignee = "@who"`},
		{words: `stop = true, settings = { on = true, limit = { 1, 3 } }`, want: "refuse no"},
		{words: `stop = true, settings = { limit = 4 }`},
		{words: `need = { estimate = true }`, want: "refuse no"},
		{words: `need = { estimate = true }`, set: func(_ *made, c *issue.Change) { c.State.Hours = &hours }},
		{words: `need = { estimate = "points" }`, set: func(_ *made, c *issue.Change) { c.State.Hours = &hours }, want: "refuse no"},
		{words: `need = { estimate = "points", assignee = true }`, set: func(_ *made, c *issue.Change) { c.State.Points = &five }, want: "refuse no"},
		{words: `need = { assignee = { "sam", "@who" } }`, set: func(_ *made, c *issue.Change) { c.State.Assignee = "alex" }},
		{words: `need = { assignee = "@settings.empty" }`, want: "broken ev.ext.setting"},
		{words: `need = { label = "ui" }`, want: "refuse no"},
		{words: `need = { checklist = "dod" }`, set: func(m *made, _ *issue.Change) { m.lists = item(false) }, want: "refuse no"},
		{words: `need = { checklist = "dod" }`, set: func(m *made, _ *issue.Change) { m.lists = item(true) }},
		{words: `need = { pull_request = true }`, want: "refuse no"},
		{words: `need = { pull_request = "merged" }`, set: func(m *made, _ *issue.Change) { m.git = pull("open", "") }, want: "refuse no"},
		{words: `need = { pull_request = "open", tests = "passed" }`, set: func(m *made, _ *issue.Change) { m.git = pull("open", "passed") }},
		{words: `need = { tests = "passed" }`, set: func(m *made, _ *issue.Change) { m.git = pull("open", "failed") }, want: "refuse no"},
		{words: `need = { tests = "passed" }`, set: func(m *made, _ *issue.Change) { m.git = pull("closed", "failed") }},
		{words: `need = { subtasks = "closed" }`, set: func(m *made, _ *issue.Change) { m.family.SubtasksOpen = 2 }, want: "refuse no"},
		{words: `need = { subtasks = "closed" }`},
		{words: `need = { comment = true }`, want: "refuse no"},
		{words: `need = { comment = true }`, set: func(_ *made, c *issue.Change) { c.Comment = "why" }},
	} {
		m, c := &made{}, change()
		if x.set != nil {
			x.set(m, &c)
		}
		s := sessionOf(t, `doska.validate "x" { event = "status", say = "no", `+x.words+` }`, x.given)
		if got := answers(t, s, m, c); got != x.want {
			t.Errorf("%s: %q, want %q", x.words, got, x.want)
		}
	}
}

func TestTableEvents(t *testing.T) {
	s := sessionOf(t, `
doska.validate "enter" { event = { "create", "sprint.enter" }, stop = true, say = "in {sprint}" }
doska.validate "leave" { event = "sprint.leave", why = "removed", stop = true, answer = "warn", say = "out {sprint}" }`, nil)
	for _, x := range [][3]string{{"create", "", "refuse in —"}, {"sprint.enter", "", "refuse in S1"}, {"sprint.leave", "removed", "warn out S1"},
		{"sprint.leave", "moved", ""}, {"status", "", ""}} {
		c := change()
		if c.Event, c.Why = x[0], x[1]; strings.HasPrefix(x[0], "sprint") {
			c.Sprint = "S1"
		}
		if got := answers(t, s, &made{}, c); got != x[2] {
			t.Errorf("%v: %q", x, got)
		}
	}
}

func TestPlacesOfAText(t *testing.T) {
	m := &made{family: issue.RuleFamily{SubtasksOpen: 2}, lists: map[string][]issue.ChecklistItemState{issue.FieldDoD: {{Text: "Docs", Required: true}, {Text: "Tests", Required: true}}}}
	s := sessionOf(t, `doska.validate "x" { event = "status", need = { checklist = "dod" },
		say = "{issue} {title} {from} {to} {who} {assignee} {items} {pull} {subtasks} {sprint} {settings.limit} {settings.empty}" }`, nil)
	if got := answers(t, s, m, change()); got != "refuse INFRA-1 Fix it Code Review Testing alex — Docs; Tests — 2 — 3 —" {
		t.Error(got)
	}
	// what people wrote is not read as a place
	c := change()
	c.State.Title = "{who}"
	s = sessionOf(t, `doska.validate "x" { event = "status", stop = true, say = "{title}" }`, nil)
	if got := answers(t, s, m, c); got != "refuse {who}" {
		t.Error(got)
	}
}

// A change checked by tables alone, or not looked at by any function, does not start the engine and reads nothing it
// was not asked for.
func TestTablesDoNotStartTheEngine(t *testing.T) {
	tables := sessionOf(t, `
doska.validate "a" { event = "status", to = "qa", need = { estimate = true }, say = "estimate" }
doska.validate "b" { event = "status", to = "qa", need = { assignee = true }, answer = "warn", say = "assignee" }`, nil)
	mixed := sessionOf(t, `
doska.validate "a" { event = "status", to = "qa", need = { estimate = true }, say = "estimate" }
doska.validate "b" { event = "status", to = "done", run = function(e) return doska.refuse("never") end }
doska.validate "c" { event = "create", run = function(e) return doska.refuse("never") end }`, nil)
	before := luarule.Starts()
	m := &made{}
	if got := answers(t, tables, m, change()); got != "refuse estimate | warn assignee" {
		t.Error(got)
	}
	if got := answers(t, mixed, m, change()); got != "refuse estimate" {
		t.Error(got)
	}
	if n := luarule.Starts() - before; n != 0 || m.reads != 0 {
		t.Errorf("the engine started %d times, %d reads", n, m.reads)
	}
	c := change()
	c.To = &workflow.WStatus{Key: "done", Category: "done"}
	if got := answers(t, mixed, m, c); got != "refuse never" || luarule.Starts()-before != 1 {
		t.Errorf("%s, started %d times", got, luarule.Starts()-before)
	}
}

func TestFunctionAndTableTogether(t *testing.T) {
	s := sessionOf(t, `
doska.rule.status(function(e) return doska.warn("old " .. e.event) end)
doska.validate "fn" { event = "status", run = function(e)
  return doska.refuse(e.event .. " " .. e.by .. " " .. e.today .. " " .. e.issue.status.key .. " " .. tostring(e.issue.closed) .. " " .. e.issue.subtasks_open)
end }
doska.validate "silent" { event = "status", run = function(e) end }
doska.validate "table" { event = "status", stop = true, say = "table" }`, nil)
	if got := answers(t, s, &made{}, change()); got != "warn old status | refuse status person 2030-01-02 qa false 0 | refuse table" {
		t.Error(got)
	}
	got, _ := issue.Ask(context.Background(), &made{}, s, change())
	if got[0].Rule != "" || got[1].Rule != "demo/fn" || got[1].Name != "Demo / fn" || got[2].Rule != "demo/table" {
		t.Errorf("%+v", got)
	}
}

// Failures are of the package: a check that works does not hide another that breaks in every write.
func TestBrokenCheckIsCounted(t *testing.T) {
	p, prog, err := compiled(t, `
doska.validate "bad" { event = "status", run = function(e) error("oops") end }
doska.validate "good" { event = "status", run = function(e) end }`)
	if err != nil {
		t.Fatal(err)
	}
	r := &Rule{ID: "demo", Name: "Demo", Rules: p.Rules, Program: prog, Projects: map[string]bool{"infra": true}}
	g := &Registry{Persist: func(context.Context, issue.RuleReport) {}}
	g.Set([]*Rule{r})
	for range MaxFails {
		s := g.Begin()
		if got := answers(t, s, &made{}, change()); !strings.HasPrefix(got, "broken") {
			t.Fatal(got)
		}
		s.End(context.Background())
	}
	if r.Fails != MaxFails {
		t.Errorf("%d failures counted", r.Fails)
	}
}

func TestMistakesOfATable(t *testing.T) {
	ok := `event = "status", stop = true, say = "no"`
	for name, x := range map[string][2]string{
		"unknown word":     {"event = \"status\",\nstop = true, say = \"no\",\nasignee = \"sam\"", "main.lua:3: unknown word asignee, did you mean assignee?"},
		"word of need":     {"event = \"status\", say = \"no\",\nneed = {\n  estimate = true,\n  test = \"passed\" }", "main.lua:4: unknown word test, did you mean tests?"},
		"far word":         {ok + ",\nzzzzzz = 1", "main.lua:2: unknown word zzzzzz; the words are event"},
		"value":            {"event = \"statsu\", stop = true, say = \"no\"", "main.lua:1: unknown value statsu, did you mean status?"},
		"type":             {ok + ",\ntype = 5", "main.lua:2: type must be string"},
		"stop":             {`event = "status", stop = false, say = "no"`, "stop must be true"},
		"no event":         {`stop = true, say = "no"`, "the word event is missing"},
		"no say":           {`event = "status", stop = true`, "the word say is missing"},
		"no action":        {`event = "status"`, "exactly one of these is needed"},
		"two actions":      {ok + ", need = { assignee = true }", "exactly one of these is needed"},
		"run and say":      {`event = "status", say = "no", run = function() end`, "say goes only with need, stop"},
		"run not function": {`event = "status", run = "x"`, "run must be function"},
		"place":            {`event = "status", stop = true, say = "{isue}"`, "unknown value isue, did you mean issue?"},
		"setting":          {ok + `, to = "@settings.statuss"`, "no setting statuss, did you mean status?"},
		"setting in say":   {`event = "status", stop = true, say = "{settings.limt}"`, "did you mean limit?"},
		"setting type":     {ok + `, to = "@settings.limit"`, "the setting limit cannot stand here"},
		"setting value":    {ok + `, settings = { limit = "x" }`, "the setting limit takes another value"},
		"answer":           {ok + `, answer = "refus"`, "did you mean refuse?"},
		"answer setting":   {ok + `, answer = "@settings.other"`, "must be a choice of refuse, warn and pass"},
		"who elsewhere":    {ok + `, label = "@who"`, "unknown value @who"},
		"why elsewhere":    {ok + `, why = "moved"`, "why goes only with"},
		"category":         {ok + `, to = { category = "dun" }`, "unknown value dun"},
		"empty need":       {`event = "status", say = "no", need = {}`, "need must be"},
	} {
		_, _, err := compiled(t, `doska.validate "x" { `+x[0]+` }`)
		if err == nil || !strings.Contains(i18n.ErrText(i18n.LangEN, err), x[1]) {
			t.Errorf("%s: %v, want %s", name, err, x[1])
		}
	}
	for name, x := range map[string][2]string{
		"dot":      {`doska.validate "start.dor" { ` + ok + ` }`, "has a dot"},
		"bad name": {`doska.validate "Start it" { ` + ok + ` }`, "the name of a check"},
		"twice":    {`doska.validate "x" { ` + ok + " }\ndoska.validate \"x\" { " + ok + ` }`, "main.lua:2: there is already a check"},
		"no table": {`doska.validate "x"`, "has no table"},
		"nothing":  {`local x = 1`, "registers no rule"},
	} {
		if _, _, err := compiled(t, x[0]); err == nil || !strings.Contains(i18n.ErrText(i18n.LangEN, err), x[1]) {
			t.Errorf("%s: %v, want %s", name, err, x[1])
		}
	}
	p, _ := Read(pack(t, entry{name: "manifest.json", text: `{"id":"ab","name":"n","version":"1","api":1}`}, entry{name: "main.lua", text: `doska.validate "x" { ` + ok + ` }`}))
	if _, err := p.Compile(); err == nil || !strings.Contains(err.Error(), "do not have validate") {
		t.Errorf("a point that is not declared: %v", err)
	}
}

func TestStoredFormOfAnotherBoard(t *testing.T) {
	for _, text := range []string{"", "x", `{"form":2}`} {
		if _, ok := ReadStored(text); ok {
			t.Errorf("%q is read", text)
		}
	}
}

func TestSayTheRule(t *testing.T) {
	p, _, err := compiled(t, `
doska.validate "a" { event = { "status", "create" }, from = { category = "active" }, to = "@settings.status", type = { "bug", "task" },
  need = { estimate = true, pull_request = "open", tests = { "passed", "" }, assignee = "@who" }, answer = "@settings.mode", say = "No {issue}" }
doska.validate "b" { event = "sprint.leave", why = "moved", settings = { on = true }, run = function() end }`)
	if err != nil {
		t.Fatal(err)
	}
	values, _ := Effective(p.Settings, nil)
	var got []string
	for _, lang := range []string{"en", "ru"} {
		s := Speaker{Lang: lang, Settings: p.Settings, Values: values, Workflow: &workflow.Workflow{Statuses: []workflow.WStatus{{Key: "qa", Label: "Testing"}}}}
		for _, c := range p.Rules.Checks {
			x := s.Say(c)
			got = append(got, x.When+" -> "+x.Then)
		}
	}
	want := []string{
		"the status changes or an issue is created, from any of the category “In progress”, to “Testing”, type: Bug or Task -> needed: an estimate in points or hours, assignee: the one who makes the change, a pull request that is open, tests of open pull requests: passed or none; otherwise a warning: “No {issue}”",
		"an issue leaves a sprint, it is moved to another sprint, setting “On”: yes -> the script decides",
	}
	if !slices.Equal(got[:2], want) {
		t.Errorf("%s", strings.Join(got[:2], "\n"))
	}
	for _, s := range got[2:] {
		if strings.Contains(s, "ext.w.") || !i18n.Cyrillic.MatchString(s) {
			t.Error(s)
		}
	}
	t.Log(strings.Join(got[2:], "\n"))
}

// A status rule that works does not forgive a check that fails at every move.
func TestStatusRuleDoesNotForgiveACheck(t *testing.T) {
	p, prog, err := compiled(t, `doska.rule.status(function() end)
doska.validate "bad" { event = "status", run = function() error("oh") end }`)
	if err != nil {
		t.Fatal(err)
	}
	g := &Registry{}
	g.Set([]*Rule{{ID: "demo", Name: "Demo", Rules: p.Rules, Program: prog, Projects: map[string]bool{"infra": false}, Settings: map[string]map[string]any{"infra": {}}}})
	for range MaxFails {
		if !g.Active() {
			t.Fatal("turned off too early")
		}
		s := g.Begin()
		if _, err := issue.Ask(context.Background(), &made{}, s, issue.Change{Event: "status", Task: 1, State: &issue.State{Project: "infra"}, To: &workflow.WStatus{Key: "done"}}); err != nil {
			t.Fatal(err)
		}
		s.End(context.Background())
	}
	if g.Active() {
		t.Error("a check that always fails does not turn the package off")
	}
}

func TestLimitsOfTables(t *testing.T) {
	many := func(n int) string {
		return fmt.Sprintf(`for i = 1, %d do doska.validate("c" .. i) { event = "create", stop = true, say = "no" } end`, n)
	}
	long := func(n int) string {
		return fmt.Sprintf(`local l = {} for i = 1, %d do l[i] = "x" .. i end
doska.validate "c" { event = "create", label = l, stop = true, say = "no" }`, n)
	}
	for _, c := range []struct {
		src, want string
	}{{many(MaxChecks), ""}, {many(MaxChecks + 1), "too many checks"}, {long(MaxValues), ""}, {long(MaxValues + 1), "label has too many values"}} {
		if _, _, err := compiled(t, c.src); (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("want %q: %v", c.want, err)
		}
	}
}
