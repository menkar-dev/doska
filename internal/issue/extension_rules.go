package issue

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// RuleSession asks the rules of extensions during one write; a nil session means there are none.
type RuleSession interface {
	// Wants reports whether a rule is on in the project, so that nothing is read for it otherwise.
	Wants(project string) bool
	// Ask runs the rules of the project; task is 0 while the issue is not there yet. The event is read only when a
	// rule is going to run.
	Ask(project string, task int64, event func() (map[string]any, error)) ([]RuleAnswer, error)
	// Created gives the errors met before the issue was there its number.
	Created(task int64)
	// Preview marks a write that is rolled back on purpose: its errors are not counted.
	Preview()
}

const (
	RuleWarn   = "warn"
	RuleRefuse = "refuse"
	RuleBroken = "broken"
)

// RuleAnswer is what one rule said when it did not let the change pass in silence.
type RuleAnswer struct {
	ID, Name, Kind string
	Text           string // of the rule, plain and bounded
	Reason         i18n.M // why a broken one did not answer
	Strict         bool
}

// RuleFacts is what a write reads for the rules besides the issue itself.
type RuleFacts interface {
	Lists
	Tags(ctx context.Context, id int64) ([]string, error)
	OpenBlockers(ctx context.Context, id int64) ([]int64, error)
	Current(ctx context.Context, id int64) (*State, error)
	// Extensions is nil when no rule can be asked in this write.
	Extensions() RuleSession
	RuleGit(ctx context.Context, task int64, project string) (RuleGit, error)
}

// RuleGit is what the board knows from git about an issue.
type RuleGit struct {
	Project  string
	Branches []string
	Pulls    []*GitPullRow
}

type ruleGitKey struct{}

type knownTagsKey struct{}

// RuleGitPrefetcher reads the git facts before the write lock is taken.
type RuleGitPrefetcher interface {
	PrefetchRuleGit(ctx context.Context, ids []int64) map[int64]RuleGit
}

// MarkedRuleGitPrefetcher does it for the issues that wait for the next sprint.
type MarkedRuleGitPrefetcher interface {
	PrefetchMarkedRuleGit(ctx context.Context) map[int64]RuleGit
}

func prefetchMarkedRuleGit(ctx context.Context, r any) context.Context {
	if p, ok := r.(MarkedRuleGitPrefetcher); ok {
		if m := p.PrefetchMarkedRuleGit(ctx); len(m) > 0 {
			return context.WithValue(ctx, ruleGitKey{}, m)
		}
	}
	return ctx
}

func prefetchRuleGit(ctx context.Context, r any, ids ...int64) context.Context {
	if p, ok := r.(RuleGitPrefetcher); ok {
		if m := p.PrefetchRuleGit(ctx, ids); len(m) > 0 {
			return context.WithValue(ctx, ruleGitKey{}, m)
		}
	}
	return ctx
}

type RuleRefusal struct {
	Name string
	Text any // the rule's own string, or why it could not run
}

// RefusedError is a move an extension did not let through.
type RefusedError struct {
	Handle any
	To     string
	Simple bool
	List   []RuleRefusal
}

type RefusedItem struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

func (e *RefusedError) Items(lang string) []RefusedItem {
	out := make([]RefusedItem, len(e.List))
	for i, r := range e.List {
		text, _ := r.Text.(string)
		if t, ok := r.Text.(i18n.Texter); ok {
			text = t.Text(lang)
		}
		out[i] = RefusedItem{Name: r.Name, Text: text}
	}
	return out
}

func (e *RefusedError) Text(lang string) string {
	var parts []string
	for _, it := range e.Items(lang) {
		parts = append(parts, it.Name+": "+it.Text)
	}
	return i18n.MsgText(lang, "err.ext.refused", []any{e.Handle, e.To, strings.Join(parts, " | ")})
}

func (e *RefusedError) Error() string        { return e.Text(i18n.LangEN) }
func (e *RefusedError) Code() string         { return "err.ext.refused" }
func (e *RefusedError) Is(target error) bool { return target == i18n.ErrInvalid }

// moveAsk is the change the rules are asked about.
type moveAsk struct {
	task     int64
	who      string
	state    *State
	from, to *workflow.WStatus // from is nil for a new issue
	simple   bool
	tags     []string // nil: read them
	blockers []int64  // of a new issue, which has no links yet
}

func (a *moveAsk) answers(ctx context.Context, tx RuleFacts, s RuleSession) ([]RuleAnswer, error) {
	return s.Ask(a.state.Project, a.task, func() (map[string]any, error) { return a.event(ctx, tx) })
}

// Change is one change of status put to the rules outside a write of the board: by the test runner of extensions.
type Change struct {
	Task     int64 // 0 for a new issue
	Who      string
	State    *State
	From, To *workflow.WStatus
	Tags     []string
	Blockers []int64
}

// Ask builds the event and asks as a write of the board does.
func Ask(ctx context.Context, tx RuleFacts, s RuleSession, c Change) ([]RuleAnswer, error) {
	m := moveAsk{task: c.Task, who: c.Who, state: c.State, from: c.From, to: c.To, tags: c.Tags, blockers: c.Blockers}
	return m.answers(ctx, tx, s)
}

func stringList(v []string) []any {
	out := make([]any, len(v))
	for i, s := range v {
		out[i] = s
	}
	return out
}

func statusFacts(s *workflow.WStatus) map[string]any {
	if s == nil {
		return map[string]any{"key": "", "label": "", "category": "backlog"}
	}
	return map[string]any{"key": s.Key, "label": s.Label, "category": s.Category}
}

// The event is all a rule sees: one issue, the move and who makes it.
func (a *moveAsk) event(ctx context.Context, tx RuleFacts) (map[string]any, error) {
	s := a.state
	iss := map[string]any{
		"key": s.Key, "type": s.Type, "title": s.Title, "description": s.Description, "project": s.Project,
		"priority": "P" + strconv.Itoa(s.Priority), "assignee": s.Assignee, "due": s.Due, "start_date": s.Start,
		"sprint": s.SprintName, "fix_version": s.FixVersion,
	}
	if s.Points != nil {
		iss["estimate"] = *s.Points
	}
	if s.Hours != nil {
		iss["estimate_hours"] = *s.Hours
	}
	if s.Value != nil {
		iss["value"] = *s.Value
	}
	custom := s.Custom
	if custom == "" {
		custom = "{}"
	}
	fields := map[string]any{}
	if err := json.Unmarshal([]byte(custom), &fields); err != nil {
		fields = map[string]any{}
	}
	lists := map[string]any{}
	for field, name := range map[string]string{FieldDoR: "dor", FieldDoD: "dod"} {
		items, err := tx.ChecklistItems(ctx, custom, field)
		if err != nil {
			return nil, err
		}
		out := make([]any, len(items))
		for i, it := range items {
			out[i] = map[string]any{"text": it.Text, "required": it.Required, "done": it.Done}
		}
		lists[name] = out
		delete(fields, field)
	}
	iss["fields"], iss["checklists"] = fields, lists

	tags := a.tags
	open := 0
	var git RuleGit
	if a.task != 0 {
		var err error
		if tags == nil {
			if tags, err = tx.Tags(ctx, a.task); err != nil {
				return nil, err
			}
		}
		blockers, err := tx.OpenBlockers(ctx, a.task)
		if err != nil {
			return nil, err
		}
		open = len(blockers)
		m, _ := ctx.Value(ruleGitKey{}).(map[int64]RuleGit)
		if got, ok := m[a.task]; ok && got.Project == s.Project {
			git = got
		} else if git, err = tx.RuleGit(ctx, a.task, s.Project); err != nil {
			return nil, err
		}
	}
	for _, b := range a.blockers {
		cur, err := tx.Current(ctx, b)
		if err != nil {
			return nil, err
		}
		if !workflow.IsClosed(cur.Category) {
			open++
		}
	}
	pulls := make([]any, len(git.Pulls))
	for i, p := range git.Pulls {
		pulls[i] = map[string]any{"number": p.Number, "title": p.Title, "state": p.State, "tests": p.Tests,
			"branch": p.Branch}
	}
	iss["labels"], iss["blockers_open"] = stringList(tags), open
	iss["branches"], iss["pulls"] = stringList(git.Branches), pulls
	return map[string]any{
		"issue": iss, "from": statusFacts(a.from), "to": statusFacts(a.to), "who": a.who,
	}, nil
}

// RuleRun is the session of one write; End is called after it, outside the write lock.
type RuleRun interface {
	RuleSession
	End(ctx context.Context)
}

type RuleSource interface {
	// Active reports whether any rule is on anywhere.
	Active() bool
	// Wants reports whether a rule is on in the project.
	Wants(project string) bool
	// Begin returns nil when none is.
	Begin() RuleRun
}
