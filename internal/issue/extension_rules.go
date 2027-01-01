package issue

import (
	"context"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/luaapi"
)

// Asks the rules of extensions during one write; nil means there are none.
type RuleSession interface {
	// Lets the caller skip reading anything for a project without rules.
	Wants(project string) bool
	Ask(e *RuleEvent) ([]RuleAnswer, error)
	// Gives the errors met before the issue existed its number.
	Created(task int64)
	// The write is rolled back on purpose, so its errors are not counted.
	Preview()
}

const (
	RuleWarn   = "warn"
	RuleRefuse = "refuse"
	RuleBroken = "broken"
)

// A rule that passes silently gives no answer.
type RuleAnswer struct {
	ID, Name, Kind string
	Rule           string // extension/check; "" for doska.rule.status, which has no name
	Text           string // the rule's own text, plain and bounded
	Reason         i18n.M // why a broken one did not answer
	Strict         bool
}

type RuleFacts interface {
	Lists
	Tags(ctx context.Context, id int64) ([]string, error)
	Current(ctx context.Context, id int64) (*State, error)
	// nil when no rule can be asked in this write
	Extensions() RuleSession
	RuleGit(ctx context.Context, task int64, project string) (RuleGit, error)
	// Counts what is not closed, with the parent as it will be (read when nil). A new issue is task 0.
	RuleFamily(ctx context.Context, task int64, parent *int64, project string) (RuleFamily, error)
	RuleBoard() RuleBoard
	NeighbourReads
	// a rule does not get values of fields the project lacks
	CustomFields(ctx context.Context) ([]FieldDef, error)
}

type RuleGit struct {
	Project  string
	Branches []string
	Pulls    []*GitPullRow
}

type ruleGitKey struct{}

type knownTagsKey struct{}

// Reads the git facts before the write lock is taken.
type RuleGitPrefetcher interface {
	PrefetchRuleGit(ctx context.Context, ids []int64) map[int64]RuleGit
}

// The same for the issues that wait for the next sprint.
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
	Rule string
	Text any // the rule's own string, or why it could not run
}

type RefusedError struct {
	Event  string
	Handle any
	To     string // the status, or the sprint when the event is about one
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
	why := strings.Join(parts, " | ")
	switch e.Event {
	case luaapi.EventCreate:
		return i18n.MsgText(lang, "err.ext.refused_create", []any{e.Handle, why})
	case luaapi.EventSprintEnter:
		return i18n.MsgText(lang, "err.ext.refused_enter", []any{e.Handle, e.To, why})
	case luaapi.EventSprintLeave:
		return i18n.MsgText(lang, "err.ext.refused_leave", []any{e.Handle, e.To, why})
	}
	return i18n.MsgText(lang, "err.ext.refused", []any{e.Handle, e.To, why})
}

func (e *RefusedError) Error() string        { return e.Text(i18n.LangEN) }
func (e *RefusedError) Code() string         { return "err.ext.refused" }
func (e *RefusedError) Is(target error) bool { return target == i18n.ErrInvalid }

// The session of one write. End is called after it, outside the write lock.
type RuleRun interface {
	RuleSession
	End(ctx context.Context)
}

type RuleSource interface {
	Active() bool
	Wants(project string) bool
	// nil when no rule is on in the project.
	Begin() RuleRun
}
