package extension

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/luarule"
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
}

// Broken is the program of an installed package that does not load: its rule stays and fails, as any broken one.
func Broken(err error) Program { return broken{err} }

type broken struct{ err error }

func (b broken) Run(map[string]any, map[string]any, luarule.Limits) (luarule.Verdict, error) {
	return luarule.Verdict{}, &luarule.Error{Text: b.err.Error()}
}

// Rule is one extension that is on somewhere.
type Rule struct {
	Version  int64
	ID, Name string
	Program  Program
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
	return &session{g: g, rules: rules, off: map[*Rule]bool{}}
}

// session is one write: its share of time and what has to be stored after it.
type session struct {
	g       *Registry
	rules   []*Rule
	off     map[*Rule]bool // turned off during this write
	spent   time.Duration
	preview bool
	report  issue.RuleReport
	answers []issue.ExtensionAnswer
}

func (s *session) Preview() { s.preview = true }

func (s *session) Wants(project string) bool {
	return slices.ContainsFunc(s.rules, func(r *Rule) bool { _, ok := r.Projects[project]; return ok && !s.off[r] })
}

func (s *session) Ask(project string, task int64, facts func() (map[string]any, error)) ([]issue.RuleAnswer, error) {
	var out []issue.RuleAnswer
	var event map[string]any
	for _, r := range s.rules {
		strict, ok := r.Projects[project]
		if !ok || s.off[r] {
			continue
		}
		a := issue.RuleAnswer{ID: r.ID, Name: r.Name, Strict: strict}
		// not a fault of the code: not counted
		if key := r.Missing[project]; key != "" {
			a.Kind, a.Reason = issue.RuleBroken, issue.Ev("ev.ext.setting", key)
			out = append(out, a)
			continue
		}
		left := WriteTime - s.spent
		if left < time.Millisecond {
			a.Kind, a.Reason = issue.RuleBroken, issue.Ev("ev.ext.no_time", int(WriteTime/time.Millisecond))
			out = append(out, a)
			continue
		}
		if event == nil {
			var err error
			if event, err = facts(); err != nil {
				return nil, err
			}
		}
		limit := min(CallTime, left)
		at := time.Now()
		v, err := r.Program.Run(event, r.Settings[project], luarule.Limits{Time: limit, Memory: CallMemory, Trial: s.g.Trial, Print: s.g.Print})
		took := time.Since(at)
		s.spent += took
		s.note(r, task, event, v.Kind, took, err)
		if err == nil {
			s.succeeded(r)
			if v.Kind != "" {
				a.Kind, a.Text = v.Kind, v.Text
				out = append(out, a)
			}
			continue
		}
		a.Kind, a.Reason = issue.RuleBroken, Reason(err)
		out = append(out, a)
		// a call cut short or not started because of the others says nothing about this rule
		if !errors.Is(err, luarule.ErrBusy) && (!errors.Is(err, luarule.ErrTime) || limit == CallTime) {
			s.failed(r, task, a.Reason)
		}
	}
	return out, nil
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
	if (len(s.report.Failures) > 0 || len(s.report.States) > 0) && s.g.Persist != nil {
		s.g.Persist(ctx, s.report)
	}
	if len(s.answers) > 0 {
		s.g.Answered(s.answers)
	}
}

func (s *session) note(r *Rule, task int64, event map[string]any, kind string, took time.Duration, err error) {
	if s.preview || s.g.Answered == nil {
		return
	}
	switch {
	case err != nil:
		kind = issue.RuleBroken
	case kind == "":
		kind = issue.RulePass
	}
	key := func(end string) string {
		st, _ := event[end].(map[string]any)
		k, _ := st["key"].(string)
		return k
	}
	who, _ := event["who"].(string)
	s.answers = append(s.answers, issue.ExtensionAnswer{Extension: r.ID, Who: who, Task: task, From: key("from"), To: key("to"), Kind: kind, Took: took})
}
