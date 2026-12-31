package extension

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/luarule"
	"github.com/menkar-dev/doska/internal/workflow"
)

// The writes of the board go one at a time, so the limits are hard.
const (
	CallTime   = 50 * time.Millisecond
	WriteTime  = 250 * time.Millisecond
	CallMemory = 16 << 20
	// MaxFails errors in a row turn an extension off.
	MaxFails = 5
)

// Program is a compiled package.
type Program interface {
	Run(event, settings map[string]any, l luarule.Limits) (luarule.Verdict, error)
	// RunCheck asks the function of the named check.
	RunCheck(name string, event, settings map[string]any, l luarule.Limits) (luarule.Verdict, error)
}

// Broken is the program of an installed package that does not load: its rule stays and fails, as any broken one.
func Broken(err error) Program { return broken{err} }

type broken struct{ err error }

func (b broken) Run(map[string]any, map[string]any, luarule.Limits) (luarule.Verdict, error) {
	return luarule.Verdict{}, &luarule.Error{Text: b.err.Error()}
}

func (b broken) RunCheck(string, map[string]any, map[string]any, luarule.Limits) (luarule.Verdict, error) {
	return b.Run(nil, nil, luarule.Limits{})
}

// Rule is one extension that is on somewhere.
type Rule struct {
	Version  int64
	ID, Name string
	Rules    Rules
	Program  Program // nil when the tables answer without it
	Fails    int
	Projects map[string]bool // project -> strict
	// by project: what doska.settings holds there, and a required setting that has no value
	Settings map[string]map[string]any
	Missing  map[string]string
}

// Registry keeps the compiled rules in memory, so that a write reads nothing about them.
type Registry struct {
	Trial bool            // the rules are asked by the editor or a test, not by a change
	Print *luarule.Output // where the rules of a trial print
	mu    sync.Mutex
	rules []*Rule
	// Persist stores a report; it is called after the write, outside its lock.
	Persist func(ctx context.Context, r issue.RuleReport)
	// Answered takes the answers of a write, called as Persist is. It must not wait.
	Answered func([]issue.ExtensionAnswer)
}

var _ issue.RuleSource = (*Registry)(nil)

func (g *Registry) Set(rules []*Rule) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.rules = rules
}

func (g *Registry) snapshot() []*Rule {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.rules)
}

func (g *Registry) Active() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.rules) > 0
}

func (g *Registry) Wants(project string) bool {
	return slices.ContainsFunc(g.snapshot(), func(r *Rule) bool { _, ok := r.Projects[project]; return ok })
}

func (g *Registry) Begin() issue.RuleRun {
	rules := g.snapshot()
	if len(rules) == 0 {
		return nil
	}
	return &session{g: g, rules: rules, off: map[*Rule]bool{}, broke: map[*Rule]bool{}, worked: map[*Rule]bool{}}
}

// session is one write: its share of time and what has to be stored after it.
type session struct {
	g       *Registry
	rules   []*Rule
	off     map[*Rule]bool // turned off during this write
	broke   map[*Rule]bool // failed in this write
	worked  map[*Rule]bool // answered in this write by a function
	spent   time.Duration
	preview bool
	report  issue.RuleReport
	answers []issue.ExtensionAnswer
	// of the extension being asked: the answers of its rules and the time they took
	kinds []string
	took  time.Duration
}

func (s *session) Preview() { s.preview = true }

func (s *session) Wants(project string) bool {
	return slices.ContainsFunc(s.rules, func(r *Rule) bool { _, ok := r.Projects[project]; return ok && !s.off[r] })
}

func (s *session) Ask(e *issue.RuleEvent) ([]issue.RuleAnswer, error) {
	var out []issue.RuleAnswer
	project := e.Project()
	for _, r := range s.rules {
		strict, ok := r.Projects[project]
		if !ok || s.off[r] || !r.Rules.Asks(e.Name) {
			continue
		}
		a := issue.RuleAnswer{ID: r.ID, Name: r.Name, Strict: strict}
		s.kinds, s.took = nil, 0
		// not a fault of the code: not counted
		if key := r.Missing[project]; key != "" {
			a.Kind, a.Reason = issue.RuleBroken, issue.Ev("ev.ext.setting", key)
			out = append(out, a)
			continue
		}
		if r.Rules.Status && e.Name == luaapi.EventStatus {
			got, failed, err := s.run(r, "", e, a)
			if err != nil {
				return nil, err
			}
			if got.Kind != "" {
				out = append(out, got)
			}
			if failed {
				s.broke[r] = true
				s.failed(r, e.Task, got.Reason)
			} else if got.Kind != issue.RuleBroken && len(r.Rules.Checks) > 0 {
				s.worked[r] = true
			} else if got.Kind != issue.RuleBroken {
				s.succeeded(r)
			}
		}
		for i := range r.Rules.Checks {
			c := &r.Rules.Checks[i]
			if s.off[r] {
				break
			}
			got, err := s.check(r, c, e, a)
			if err != nil {
				return nil, err
			}
			if got.Kind != "" {
				out = append(out, got)
			}
		}
		s.note(r, e)
	}
	return out, nil
}

// check asks one doska.validate; an empty Kind lets the change pass.
func (s *session) check(r *Rule, c *Check, e *issue.RuleEvent, a issue.RuleAnswer) (issue.RuleAnswer, error) {
	settings := r.Settings[e.Project()]
	a.Name, a.Rule = r.Name+" / "+c.Name, r.ID+"/"+c.Name
	if ok, err := c.matches(e, settings); !ok || err != nil {
		return issue.RuleAnswer{}, err
	}
	if !c.Run {
		at := time.Now()
		var err error
		a.Kind, a.Text, a.Reason, err = c.answer(e, settings)
		s.kinds, s.took = append(s.kinds, a.Kind), s.took+time.Since(at)
		return a, err
	}
	got, failed, err := s.run(r, c.Name, e, a)
	if err != nil {
		return got, err
	}
	if failed {
		s.broke[r] = true
		s.failed(r, e.Task, issue.Ev("ev.ext.check", c.Name, got.Reason))
	} else if got.Kind != issue.RuleBroken {
		s.worked[r] = true
	}
	return got, nil
}

// run starts the engine, name "" for the status rule. failed: the error is to be counted.
func (s *session) run(r *Rule, name string, e *issue.RuleEvent, a issue.RuleAnswer) (_ issue.RuleAnswer, failed bool, _ error) {
	left := WriteTime - s.spent
	if left < time.Millisecond {
		a.Kind, a.Reason = issue.RuleBroken, issue.Ev("ev.ext.no_time", int(WriteTime/time.Millisecond))
		return a, false, nil
	}
	var event map[string]any
	var err error
	if _, dead := r.Program.(broken); !dead { // it answers without them
		if event, err = e.Facts(); err != nil {
			return a, false, err
		}
	}
	limit := min(CallTime, left)
	l := luarule.Limits{Time: limit, Memory: CallMemory, Trial: s.g.Trial, Print: s.g.Print, Read: readerOf(e)}
	settings := r.Settings[e.Project()]
	at := time.Now()
	var v luarule.Verdict
	if name == "" {
		v, err = r.Program.Run(event, settings, l)
	} else {
		v, err = r.Program.RunCheck(name, event, settings, l)
	}
	took := time.Since(at)
	s.spent += took
	s.took += took
	var lost *luarule.LostError
	if errors.As(err, &lost) {
		return a, false, lost.Err
	}
	if err == nil {
		s.kinds = append(s.kinds, v.Kind)
		a.Kind, a.Text = v.Kind, v.Text
		return a, false, nil
	}
	s.kinds = append(s.kinds, issue.RuleBroken)
	a.Kind, a.Reason = issue.RuleBroken, Reason(err)
	// a call cut short or not started because of the others says nothing about this rule
	return a, !errors.Is(err, luarule.ErrBusy) && (!errors.Is(err, luarule.ErrTime) || limit == CallTime), nil
}

// readerOf answers what the rule reads of the board while it runs.
func readerOf(e *issue.RuleEvent) luarule.Reader {
	return func(name string, args []any, left time.Duration) (any, error) {
		v, total, err := e.Read(name, args, left)
		var lost *issue.RuleLostError
		switch {
		case errors.As(err, &lost):
			return nil, &luarule.LostError{Err: lost.Err}
		case errors.Is(err, issue.ErrRuleTime):
			return nil, luarule.ErrTime
		case err != nil:
			return nil, err
		}
		if list, ok := v.([]any); ok && name == luaapi.ReadSearch {
			return luarule.List{Items: list, Total: total}, nil
		}
		return v, nil
	}
}

func (s *session) Created(task int64) {
	for i := range s.report.Failures {
		if s.report.Failures[i].Task == 0 {
			s.report.Failures[i].Task = task
		}
	}
	for i := range s.answers {
		if s.answers[i].Task == 0 {
			s.answers[i].Task = task
		}
	}
}

// Reason says in the reader's language why a rule did not answer.
func Reason(err error) i18n.M {
	switch {
	case errors.Is(err, luarule.ErrTime):
		return issue.Ev("ev.ext.time", int(CallTime/time.Millisecond))
	case errors.Is(err, luarule.ErrBusy):
		return issue.Ev("ev.ext.busy")
	case errors.Is(err, luarule.ErrMemory):
		return issue.Ev("ev.ext.memory", CallMemory>>20)
	}
	return issue.Ev("ev.ext.error", err.Error())
}

func (s *session) state(r *Rule, st issue.RuleState) {
	st.Version = r.Version
	if s.report.States == nil {
		s.report.States = map[string]issue.RuleState{}
	}
	s.report.States[r.ID] = st
}

func (s *session) succeeded(r *Rule) {
	if s.preview {
		return
	}
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	if r.Fails > 0 {
		r.Fails = 0
		s.state(r, issue.RuleState{})
	}
}

func (s *session) failed(r *Rule, task int64, reason i18n.M) {
	if s.preview {
		return
	}
	s.g.mu.Lock()
	defer s.g.mu.Unlock()
	r.Fails++
	s.report.Failures = append(s.report.Failures, issue.ExtensionFailure{Extension: r.ID, Task: task, Reason: reason})
	st := issue.RuleState{Fails: r.Fails, TurnedOff: r.Fails >= MaxFails}
	if st.TurnedOff {
		s.off[r] = true
		s.g.rules = slices.DeleteFunc(s.g.rules, func(x *Rule) bool { return x == r })
	}
	s.state(r, st)
}

func (s *session) End(ctx context.Context) {
	// a package has many rules: one that works does not forgive another that fails in the same write
	for r := range s.worked {
		if !s.broke[r] && !s.off[r] {
			s.succeeded(r)
		}
	}
	if (len(s.report.Failures) > 0 || len(s.report.States) > 0) && s.g.Persist != nil {
		s.g.Persist(ctx, s.report)
	}
	if len(s.answers) > 0 {
		s.g.Answered(s.answers)
	}
}

// note keeps one answer for all the rules of the extension that were asked: the hardest. A move between
// sprints has no statuses to show.
func (s *session) note(r *Rule, e *issue.RuleEvent) {
	if s.preview || s.g.Answered == nil || len(s.kinds) == 0 {
		return
	}
	kind := issue.RulePass
	for _, k := range []string{issue.RuleRefuse, issue.RuleWarn, issue.RuleBroken} {
		if slices.Contains(s.kinds, k) {
			kind = k
			break
		}
	}
	key := func(st *workflow.WStatus) string {
		if st == nil {
			return ""
		}
		return st.Key
	}
	a := issue.ExtensionAnswer{Extension: r.ID, Who: e.Who, Task: e.Task, Kind: kind, Took: s.took}
	if e.Name == luaapi.EventStatus || e.Name == luaapi.EventCreate {
		a.From, a.To = key(e.From), key(e.To)
	}
	s.answers = append(s.answers, a)
}
