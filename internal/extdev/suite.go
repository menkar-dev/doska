package extdev

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/extension"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/luarule"
	"github.com/menkar-dev/doska/internal/workflow"
)

// what a test file may take to build its cases
var testLimits = luarule.Limits{Time: time.Second, Memory: 64 << 20}

const maxBlockers = 1000 // each becomes a link of the made-up issue

// Board is the made-up board of one test file.
type Board struct {
	Project  string
	Today    string
	Statuses []workflow.WStatus
	issues   []*neighbour
}

// standard_workflow.json of the board; a test holds them together
var StandardStatuses = []workflow.WStatus{
	{Key: "to_do", Label: "To Do", Category: "backlog"},
	{Key: "in_progress", Label: "In Progress", Category: "active"},
	{Key: "review", Label: "Code Review", Category: "active"},
	{Key: "qa", Label: "Testing", Category: "active"},
	{Key: "waiting_owner", Label: "Waiting for Owner", Category: "waiting"},
	{Key: "done", Label: "Done", Category: "done"},
	{Key: "cancelled", Label: "Won't Do", Category: "cancelled"},
}

func (b *Board) status(key string) *workflow.WStatus {
	i := slices.IndexFunc(b.Statuses, func(s workflow.WStatus) bool { return s.Key == key })
	if i < 0 {
		return nil
	}
	return &b.Statuses[i]
}

// Case is one change of status and what the rule is expected to say.
type Case struct {
	File string
	Line int
	Name string

	Board    *Board
	Event    string
	Rule     string // the only check to ask; "" for all
	From, To string
	Who, By  string
	Comment  string
	Sprint   string
	Why      string
	Issue    map[string]any // as the test gave it
	Settings map[string]any // as the test gave them
	Want     string
	Text     string
}

// Answer of the rule to a case; Kind is "pass", "warn", "refuse" or "broken".
type Answer struct {
	Kind, Text string
	Printed    string
}

// Cases reads tests/*.lua of the folder, in the order of the files.
func Cases(dir string) ([]*Case, error) {
	entries, err := os.ReadDir(filepath.Join(dir, testsDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var out []*Case
	for _, e := range entries {
		if e.IsDir() || path.Ext(e.Name()) != ".lua" || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		name := testsDir + "/" + e.Name()
		src, err := os.ReadFile(filepath.Join(dir, testsDir, e.Name()))
		if err != nil {
			return nil, err
		}
		cases, err := casesOf(luarule.File{Name: name, Source: src})
		if err != nil {
			return nil, err
		}
		out = append(out, cases...)
	}
	return out, nil
}

func casesOf(f luarule.File) ([]*Case, error) {
	calls, err := luarule.Record(f, []string{"test", "board"}, testLimits)
	switch {
	case errors.Is(err, luarule.ErrTime) || errors.Is(err, luarule.ErrMemory):
		return nil, fmt.Errorf("%s: %s", f.Name, extension.Reason(err).Text(i18n.LangEN))
	case err != nil:
		return nil, err
	}
	board := &Board{Project: "DEMO", Statuses: StandardStatuses}
	var out []*Case
	for _, c := range calls {
		at := func(err error) error { return fmt.Errorf("%s:%d: %w", f.Name, c.Line, err) }
		if c.Name == "board" {
			if len(out) > 0 || len(c.Args) != 1 {
				return nil, at(errors.New("board { ... } takes one table and goes before the cases"))
			}
			if err := check(c.Args[0], "doska.Board", "board"); err != nil {
				return nil, at(err)
			}
			if err := board.set(c.Args[0].(map[string]any)); err != nil {
				return nil, at(err)
			}
			continue
		}
		if len(c.Args) != 2 {
			return nil, at(errors.New("test(name, case) takes a name and a table"))
		}
		name, ok := c.Args[0].(string)
		if !ok {
			return nil, at(errors.New("the name of a test is a text"))
		}
		if err := check(c.Args[1], "doska.Case", "case"); err != nil {
			return nil, at(err)
		}
		m := c.Args[1].(map[string]any)
		one := &Case{File: f.Name, Line: c.Line, Name: name, Board: board, Event: luaapi.EventStatus, Who: "tester", By: luaapi.ByPerson}
		for _, req := range []string{"from", "to", "want"} {
			if _, ok := m[req]; !ok {
				return nil, at(fmt.Errorf("case.%s is missing", req))
			}
		}
		one.From, one.To, one.Want = m["from"].(string), m["to"].(string), m["want"].(string)
		for k, into := range map[string]*string{"event": &one.Event, "rule": &one.Rule, "who": &one.Who, "by": &one.By,
			"comment": &one.Comment, "sprint": &one.Sprint, "why": &one.Why} {
			if v, ok := m[k].(string); ok {
				*into = v
			}
		}
		if err := one.checkEvent(); err != nil {
			return nil, at(err)
		}
		one.Text, _ = m["text"].(string)
		switch v := m["issue"].(type) {
		case map[string]any:
			one.Issue = v
		case string:
			if one.Issue, err = board.asCase(v); err != nil {
				return nil, at(err)
			}
		}
		one.Settings, _ = m["settings"].(map[string]any)
		if one.From == "" {
			for _, k := range []string{"key", "checklists", "branches", "pulls", "subtasks_open"} {
				if _, ok := one.Issue[k]; ok {
					return nil, at(fmt.Errorf("case.issue.%s: a new issue has none, the board gives it empty", k))
				}
			}
		}
		if one.From != "" && board.status(one.From) == nil {
			return nil, at(fmt.Errorf("the board has no status %q", one.From))
		}
		if board.status(one.To) == nil {
			return nil, at(fmt.Errorf("the board has no status %q", one.To))
		}
		out = append(out, one)
	}
	return out, nil
}

// checkEvent keeps a case to what the board may send.
func (c *Case) checkEvent() error {
	in := func(field, v, set string) error {
		if values := luaapi.ValueSets[set]; !slices.Contains(values, v) {
			return fmt.Errorf("case.%s: %q is not one of %s", field, v, strings.Join(values, ", "))
		}
		return nil
	}
	if err := in("event", c.Event, luaapi.ValuesEvent); err != nil {
		return err
	}
	leaves := c.Event == luaapi.EventSprintLeave
	switch {
	case leaves && c.Why == "":
		c.Why = luaapi.WhyRemoved
	case leaves:
		return in("why", c.Why, luaapi.ValuesWhy)
	case c.Why != "":
		return fmt.Errorf("case.why goes only with event = %q", luaapi.EventSprintLeave)
	}
	switch {
	case c.Event == luaapi.EventCreate && c.From != "":
		return errors.New(`case.from: a new issue has none, write from = ""`)
	case c.Sprint != "" && !leaves && c.Event != luaapi.EventSprintEnter:
		return errors.New("case.sprint goes only with the events of a sprint; the sprint of the issue is case.issue.sprint")
	}
	return nil
}

func (b *Board) set(m map[string]any) error {
	if day, ok := m["today"].(string); ok {
		if _, err := time.Parse(time.DateOnly, day); err != nil {
			return errors.New("today is a date, YYYY-MM-DD")
		}
		b.Today = day
	}
	if p, ok := m["project"].(string); ok {
		b.Project = p
	}
	if v, given := m["statuses"]; given {
		if err := b.setStatuses(v); err != nil {
			return err
		}
	}
	return b.setIssues(m["issues"])
}

func (b *Board) setStatuses(v any) error {
	list, _ := v.([]any)
	if len(list) == 0 {
		return errors.New("statuses is empty: give at least one, or leave it out for the standard workflow")
	}
	b.Statuses = nil
	for _, v := range list {
		s := v.(map[string]any)
		key, _ := s["key"].(string)
		label, _ := s["label"].(string)
		category, _ := s["category"].(string)
		if key == "" || !slices.Contains([]string{"backlog", "active", "waiting", "done", "cancelled"}, category) {
			return errors.New("a status needs a key and a category: backlog, active, waiting, done or cancelled")
		}
		if label == "" {
			label = key
		}
		b.Statuses = append(b.Statuses, workflow.WStatus{Key: key, Label: label, Category: category})
	}
	return nil
}

// values are what the project of the case would have: the defaults under what the test gave.
func (c *Case) values(settings []extension.Setting) (map[string]any, string, error) {
	for _, k := range slices.Sorted(maps.Keys(c.Settings)) {
		i := slices.IndexFunc(settings, func(s extension.Setting) bool { return s.Key == k })
		if i < 0 {
			return nil, "", fmt.Errorf("case.settings.%s: the manifest has no such setting", k)
		}
		if _, ok := settings[i].Value(c.Settings[k]); !ok {
			return nil, "", fmt.Errorf("case.settings.%s: not a value of a %s setting", k, settings[i].Type)
		}
	}
	values, missing := extension.Effective(settings, c.Settings)
	return values, missing, nil
}

// Run puts a case to the package the way a write of the board does: its event, its limits, its reading of the answer.
func Run(b *Built, c *Case) (Answer, error) {
	a, broken, err := askRule(b, c)
	if broken.Key != "" {
		a.Text = broken.Text(i18n.LangEN)
	}
	return a, err
}

// askRule leaves the reason of a broken rule untranslated.
func askRule(b *Built, c *Case) (a Answer, broken i18n.M, err error) {
	var none i18n.M
	out := &luarule.Output{}
	defer func() { a.Printed = out.String() }()
	from, to := c.Board.status(c.From), c.Board.status(c.To)
	values, missing, err := c.values(b.Package.Settings)
	if err != nil {
		return Answer{}, none, err
	}
	// the board asks nothing when the status stays, or when an issue is created in the backlog
	if c.Event == luaapi.EventStatus && (c.From == c.To || (from == nil && to.Category == "backlog")) {
		return Answer{Kind: "pass"}, none, nil
	}
	rules := b.Package.Rules
	if c.Rule != "" {
		i := slices.IndexFunc(rules.Checks, func(x extension.Check) bool { return x.Name == c.Rule })
		if i < 0 {
			return Answer{}, none, fmt.Errorf("case.rule: the package has no check %q", c.Rule)
		}
		rules = extension.Rules{Checks: rules.Checks[i : i+1]}
	}
	facts, change, err := c.facts()
	if err != nil {
		return Answer{}, none, err
	}
	change.From, change.To = from, to
	g := &extension.Registry{Trial: true, Print: out}
	g.Set([]*extension.Rule{{ID: b.Package.ID, Name: b.Package.Name, Rules: rules, Program: b.Program,
		Projects: map[string]bool{change.State.Project: false},
		Settings: map[string]map[string]any{change.State.Project: values},
		Missing:  map[string]string{change.State.Project: missing}}})
	session := g.Begin()
	session.Preview()
	got, err := issue.Ask(context.Background(), facts, session, change)
	if err != nil {
		return Answer{}, none, err
	}
	a, broken = together(got)
	return a, broken, nil
}

// together is how the board puts the answers of several checks: a refusal goes before the warnings, which make one
// question. A broken rule is what its author has to see first.
func together(got []issue.RuleAnswer) (out Answer, broken i18n.M) {
	out.Kind = issue.RulePass
	for _, a := range got {
		switch {
		case a.Kind == issue.RuleBroken:
			return Answer{Kind: issue.RuleBroken}, a.Reason
		case out.Kind == a.Kind:
			out.Text += "\n" + a.Text
		case out.Kind == issue.RulePass || a.Kind == issue.RuleRefuse:
			out = Answer{Kind: a.Kind, Text: a.Text}
		}
	}
	return out, broken
}

// decode moves a value of a test into its Go form through JSON, over what is already there.
func decode(v, into any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

func (c *Case) facts() (*facts, issue.Change, error) {
	var in struct {
		Key, Type, Title, Description, Project, Assignee, Due, Sprint string
		Priority                                                      string
		Start                                                         string `json:"start_date"`
		FixVersion                                                    string `json:"fix_version"`
		Estimate, Value                                               *int
		Hours                                                         *float64 `json:"estimate_hours"`
		Fields                                                        map[string]any
		Checklists                                                    struct {
			Dor, Dod json.RawMessage
		}
		Labels, Branches json.RawMessage
		Blockers         int `json:"blockers_open"`
		Parent           string
		Subtasks         int `json:"subtasks_open"`
		Pulls            json.RawMessage
	}
	in.Type, in.Project = "task", c.Board.Project
	change := issue.Change{Event: c.Event, Who: c.Who, By: c.By, Comment: c.Comment, Sprint: c.Sprint, Why: c.Why}
	if err := decode(c.Issue, &in); err != nil {
		return nil, change, err
	}
	if c.From != "" {
		change.Task, in.Key = 1, cmp.Or(in.Key, in.Project+"-1")
	}
	typ, err := issue.StandardTypes.Norm(in.Type)
	if err != nil {
		return nil, change, errors.New(i18n.ErrText(i18n.LangEN, err))
	}
	in.Type = cmp.Or(typ, "task")
	prio, err := issue.ParsePriority(in.Priority)
	if err != nil {
		return nil, change, errors.New(i18n.ErrText(i18n.LangEN, err))
	}

	if in.Subtasks < 0 {
		return nil, change, errors.New("case.issue.subtasks_open: from 0")
	}
	f := &facts{made: c.Board, git: issue.RuleGit{Project: in.Project}, family: issue.RuleFamily{Parent: in.Parent, SubtasksOpen: in.Subtasks},
		board: issue.RuleBoard{Today: cmp.Or(c.Board.Today, time.Now().Format(time.DateOnly))}}
	// an empty Lua table arrives as {}: only a list is read
	list := func(raw json.RawMessage, into any) error {
		if len(raw) == 0 || raw[0] != '[' {
			return nil
		}
		return json.Unmarshal(raw, into)
	}
	custom := map[string]any{}
	for k, v := range in.Fields {
		custom[k] = v
	}
	for field, raw := range map[string]json.RawMessage{issue.FieldDoR: in.Checklists.Dor, issue.FieldDoD: in.Checklists.Dod} {
		items := []issue.ChecklistItemState{}
		if err := list(raw, &items); err != nil {
			return nil, change, err
		}
		custom[field] = items
	}
	var pulls []struct {
		Number                      *int
		State, Title, Tests, Branch string
	}
	if err := errors.Join(list(in.Labels, &f.tags), list(in.Branches, &f.git.Branches), list(in.Pulls, &pulls)); err != nil {
		return nil, change, err
	}
	for i, p := range pulls {
		row := &issue.GitPullRow{}
		row.Number, row.State = i+1, "open"
		if p.Number != nil {
			row.Number = *p.Number
		}
		if p.State != "" {
			row.State = p.State
		}
		row.Title, row.Tests, row.Branch = p.Title, p.Tests, p.Branch
		f.git.Pulls = append(f.git.Pulls, row)
	}
	// as the board does inside one repository: the highest number first
	slices.SortStableFunc(f.git.Pulls, func(a, b *issue.GitPullRow) int { return b.Number - a.Number })
	if in.Blockers < 0 || in.Blockers > maxBlockers {
		return nil, change, fmt.Errorf("case.issue.blockers_open: from 0 to %d", maxBlockers)
	}
	for i := range in.Blockers {
		f.blockers = append(f.blockers, int64(i+2))
	}
	f.family.BlockersOpen = in.Blockers
	f.tags = issue.NormTags(f.tags) // as the board stores them
	// a new issue has neither git facts nor links yet, only the blockers named at its creation
	if change.Task == 0 {
		change.Tags, change.Blockers = f.tags, f.blockers
	}
	raw, err := json.Marshal(custom)
	if err != nil {
		return nil, change, err
	}
	change.State = &issue.State{Key: in.Key, Type: in.Type, Title: in.Title, Description: in.Description, Project: in.Project,
		Priority: prio, Assignee: in.Assignee, Due: in.Due, Start: in.Start, SprintName: in.Sprint, FixVersion: in.FixVersion,
		Points: in.Estimate, Hours: in.Hours, Value: in.Value, Custom: string(raw)}
	return f, change, nil
}

// facts answers the board's questions about one made-up issue.
type facts struct {
	made     *Board
	tags     []string
	blockers []int64
	git      issue.RuleGit
	family   issue.RuleFamily
	board    issue.RuleBoard
}

func (f *facts) ChecklistFields(context.Context, string) (map[string]issue.ChecklistView, error) {
	return nil, nil
}

func (f *facts) ChecklistItems(_ context.Context, custom, field string) ([]issue.ChecklistItemState, error) {
	m, err := issue.ParseCustom(custom)
	if err != nil {
		return nil, err
	}
	return issue.ItemsOf(m, field)
}

func (f *facts) Tags(context.Context, int64) ([]string, error) { return f.tags, nil }
func (f *facts) Current(context.Context, int64) (*issue.State, error) {
	return &issue.State{Category: "active"}, nil
}
func (f *facts) RuleFamily(context.Context, int64, *int64, string) (issue.RuleFamily, error) {
	return f.family, nil
}
func (f *facts) RuleBoard() issue.RuleBoard                             { return f.board }
func (f *facts) CustomFields(context.Context) ([]issue.FieldDef, error) { return nil, nil }
func (f *facts) Extensions() issue.RuleSession                          { return nil }
func (f *facts) RuleGit(context.Context, int64, string) (issue.RuleGit, error) {
	return f.git, nil
}
