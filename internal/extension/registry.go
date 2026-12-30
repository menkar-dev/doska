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

type program interface {
	Run(event map[string]any, l luarule.Limits) (luarule.Verdict, error)
}

// Rule is one extension that is on somewhere.
type Rule struct {
	ID, Name string
	Program  program
	Fails    int
	Projects map[string]bool // project -> strict
}

// Report is what one write leaves to be stored.
type Report struct {
	Failures []issue.ExtensionFailure
	// States of the extensions whose count of errors changed.
	States map[string]State
}

type State struct {
	Fails     int
	TurnedOff bool
}

// Registry keeps the compiled rules in memory, so that a write reads nothing about them.
type Registry struct {
	mu    sync.Mutex
	rules []*Rule
	// Persist stores a report; it is called after the write, outside its lock.
	Persist func(ctx context.Context, r Report)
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
	report  Report
}

func (s *session) Preview() { s.preview = true }

func (s *session) Wants(project string) bool {
	return slices.ContainsFunc(s.rules, func(r *Rule) bool { _, ok := r.Projects[project]; return ok })
}

func (s *session) Ask(project string, task int64, event map[string]any) []issue.RuleAnswer {
	var out []issue.RuleAnswer
	for _, r := range s.rules {
		strict, ok := r.Projects[project]
		if !ok || s.off[r] {
			continue
		}
		a := issue.RuleAnswer{ID: r.ID, Name: r.Name, Strict: strict}
		left := WriteTime - s.spent
		if left < time.Millisecond {
			a.Kind, a.Reason = issue.RuleBroken, issue.Ev("ev.ext.no_time", int(WriteTime/time.Millisecond))
			out = append(out, a)
			continue
		}
		limit := min(CallTime, left)
		at := time.Now()
		v, err := r.Program.Run(event, luarule.Limits{Time: limit, Memory: CallMemory})
		s.spent += time.Since(at)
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
		// a call cut short by what the others spent says nothing about this rule
		if !errors.Is(err, luarule.ErrTime) || limit == CallTime {
			s.failed(r, task, a.Reason)
		}
	}
	return out
}

// Reason says in the reader's language why a rule did not answer.
func Reason(err error) i18n.M {
	switch {
	case errors.Is(err, luarule.ErrTime):
		return issue.Ev("ev.ext.time", int(CallTime/time.Millisecond))
	case errors.Is(err, luarule.ErrMemory):
		return issue.Ev("ev.ext.memory", CallMemory>>20)
	}
	return issue.Ev("ev.ext.error", err.Error())
}

func (s *session) state(r *Rule, st State) {
	if s.report.States == nil {
		s.report.States = map[string]State{}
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
		s.state(r, State{})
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
	st := State{Fails: r.Fails, TurnedOff: r.Fails >= MaxFails}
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
}
