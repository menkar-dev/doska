package issue

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/workflow"
)

type Lists interface {
	// Проект без записи — выключен, режим none.
	ChecklistFields(ctx context.Context, project string) (map[string]ChecklistView, error)
	ChecklistItems(ctx context.Context, custom, field string) ([]ChecklistItemState, error)
}

// requiredOnly — только обязательные.
func checklistComplete(items []ChecklistItemState, requiredOnly bool) []string {
	var unmet []string
	for _, it := range items {
		if (it.Required || !requiredOnly) && !it.Done {
			unmet = append(unmet, it.Text)
		}
	}
	return unmet
}

var validators = map[string]func([]ChecklistItemState, bool) []string{
	"checklist_complete": checklistComplete,
}

const (
	FieldDoR = "cf_dor"
	FieldDoD = "cf_dod"
)

// Names of the rules of the standard process. They go out in refusals and are never renamed.
const (
	RuleCreateBacklog   = "create.status.backlog"
	RuleStartDoR        = "start.dor"
	RuleCloseDoD        = "close.dod"
	RuleMoveGraph       = "move.graph"
	RuleSprintNoBacklog = "sprint.enter.no_backlog"
	RuleSprintFinished  = "sprint.leave.finished"
	RuleSprintLeave     = "sprint.leave.status"
	RuleSprintPostpone  = "sprint.postpone.status"
)

// RuledError is a refusal with the names of the standard rules behind it.
type RuledError struct {
	Rules []string
	Err   error
}

func (e *RuledError) Error() string { return e.Err.Error() }
func (e *RuledError) Unwrap() error { return e.Err }

func ruled(rule string, err error) error {
	if err == nil {
		return nil
	}
	return &RuledError{Rules: []string{rule}, Err: err}
}

// RulesOf names the rules that refused or warned: of the standard process, and the checks of extensions with the id of
// the extension before the name. nil when none of them did.
func RulesOf(err error) []string {
	var re *RuledError
	if errors.As(err, &re) {
		return re.Rules
	}
	var out []string
	var ext *RefusedError
	if errors.As(err, &ext) {
		for _, r := range ext.List {
			if r.Rule != "" {
				out = append(out, r.Rule)
			}
		}
		return out
	}
	for _, l := range UnmetOf(err) {
		if l.Rule != "" && !slices.Contains(out, l.Rule) {
			out = append(out, l.Rule)
		}
	}
	return out
}

type transitionRule struct {
	name, field, label, validator string
	applies                       func(from, to string) bool
}

// Отменённая не проверяется; возврат из cancelled в работу — не выход из Backlog, DoR не срабатывает.
var transitionRules = []transitionRule{
	{RuleStartDoR, FieldDoR, "DoR", "checklist_complete", func(from, to string) bool {
		return from == "backlog" && to != "backlog" && to != "cancelled"
	}},
	{RuleCloseDoD, FieldDoD, "DoD", "checklist_complete", func(from, to string) bool {
		return to == "done" && from != "done"
	}},
}

type ruleHit struct {
	rule, field, label string
	unmet              []string
	event              string // of an extension: what it was asked about
}

// Структурой: в тексте пункта может быть «; ».
type UnmetList struct {
	Field string   `json:"field"`
	Label string   `json:"label"`
	Items []string `json:"items"`
	Rule  string   `json:"rule,omitempty"`
}

func (h ruleHit) String() string { return h.label + ": " + strings.Join(h.unmet, "; ") }

// Отвечает 409.
type WarnError struct {
	Warnings []string
	Unmet    []UnmetList
}

func (e *WarnError) Error() string { return e.Text(i18n.LangEN) }

func (e *WarnError) Text(lang string) string {
	if slices.ContainsFunc(e.Unmet, func(l UnmetList) bool { return strings.HasPrefix(l.Field, "ext:") }) {
		return i18n.Tr(lang, "err.ext.warn", strings.Join(e.Warnings, " | "))
	}
	return i18n.Tr(lang, "err.rules.warn", strings.Join(e.Warnings, " | "))
}

func (e *WarnError) Code() string { return "err.rules.warn" }

func (e *WarnError) Is(target error) bool { return target == i18n.ErrConflict }

// Список читается только при смене категории.
func evalTransitionRules(ctx context.Context, l Lists, project, custom, from, to string) (block, warn []ruleHit, err error) {
	if from == to {
		return nil, nil, nil
	}
	var fs map[string]ChecklistView
	for _, r := range transitionRules {
		if !r.applies(from, to) {
			continue
		}
		if fs == nil {
			var err error
			if fs, err = l.ChecklistFields(ctx, project); err != nil {
				return nil, nil, err
			}
		}
		c, known := fs[r.field]
		if !known || !c.Enabled || c.Mode == "none" {
			continue
		}
		items, err := l.ChecklistItems(ctx, custom, r.field)
		if err != nil {
			return nil, nil, err
		}
		unmet := validators[r.validator](items, true)
		if len(unmet) == 0 {
			continue
		}
		hit := ruleHit{rule: r.name, field: r.field, label: r.label, unmet: unmet}
		if c.Mode == "block" {
			block = append(block, hit)
		} else {
			warn = append(warn, hit)
		}
	}
	return block, warn, nil
}

// ruleStep is one event put to the rules of one project. The standard ones are asked about a change of status only.
type ruleStep struct {
	event    string
	sprint   string
	why      string
	state    *State            // the issue as the step leaves it, in the project whose rules are asked
	from, to *workflow.WStatus // from is nil for an issue that is new to the project
	fromCat  string
	simple   bool // packages do not act in a simple project
}

type stepsAsk struct {
	handle   any
	who      string
	task     int64
	custom   string
	tags     []string // nil: read them
	blockers []int64  // of a new issue, which has no links yet
	parent   *int64   // nil: it does not change
	comment  string
	ack      bool
	warned   *[]string
}

func movedKey(event, status, other string) string {
	if event == luaapi.EventStatus {
		return status
	}
	return other
}

// askRules is the only place where a write asks the rules. A refusal of any step (400) comes before the warnings of
// all of them (WarnError, without ack).
func askRules(ctx context.Context, tx RuleFacts, a stepsAsk, steps []ruleStep) ([]i18n.M, error) {
	var events []i18n.M
	var warn []ruleHit
	reads := &ruleReads{custom: a.custom, tags: a.tags, blockers: a.blockers, parent: a.parent}
	for _, st := range steps {
		var block, soft []ruleHit
		if st.event == luaapi.EventStatus {
			var err error
			if block, soft, err = evalTransitionRules(ctx, tx, st.state.Project, a.custom, st.fromCat, st.to.Category); err != nil {
				return nil, err
			}
		}
		if len(block) > 0 {
			parts, names := make([]string, len(block)), make([]string, len(block))
			for i, h := range block {
				parts[i], names[i] = h.String(), h.rule
			}
			return nil, &RuledError{Rules: names, Err: i18n.Invalid("err.rules.unmet", a.handle, strings.Join(parts, " | "))}
		}
		answers, err := askExtensions(ctx, tx, a, st, reads)
		if err != nil {
			return nil, err
		}
		var refused []RuleRefusal
		for _, x := range answers {
			switch {
			case x.Kind == RuleRefuse:
				refused = append(refused, RuleRefusal{Name: x.Name, Rule: x.Rule, Text: x.Text})
			case x.Kind == RuleBroken && x.Strict:
				refused = append(refused, RuleRefusal{Name: x.Name, Rule: x.Rule, Text: Ev("ev.ext_strict", x.Reason)})
			case x.Kind == RuleBroken:
				events = append(events, Ev(movedKey(st.event, "ev.ext_broke", "ev.ext_broke_other"), x.Name, x.Reason))
			case x.Kind == RuleWarn:
				soft = append(soft, ruleHit{rule: x.Rule, field: "ext:" + x.ID, label: x.Name, unmet: []string{x.Text}, event: st.event})
			}
		}
		if len(refused) > 0 {
			to := st.to.Label
			if st.event == luaapi.EventSprintEnter || st.event == luaapi.EventSprintLeave {
				to = st.sprint
			}
			return nil, &RefusedError{Event: st.event, Handle: a.handle, To: to, List: refused}
		}
		for _, h := range soft {
			same := func(x ruleHit) bool {
				return x.field == h.field && x.label == h.label && slices.Equal(x.unmet, h.unmet)
			}
			if !slices.ContainsFunc(warn, same) {
				warn = append(warn, h)
			}
		}
	}
	if len(warn) == 0 {
		return events, nil
	}
	var warnings []string
	var lists []UnmetList
	for _, h := range warn {
		warnings = append(warnings, h.String())
		lists = append(lists, UnmetList{Field: h.field, Label: h.label, Items: h.unmet, Rule: h.rule})
		key := "ev.moved_unmet"
		if h.event != "" {
			key = movedKey(h.event, "ev.ext_warned", "ev.ext_warned_other")
		}
		events = append(events, Ev(key, h.label, strings.Join(h.unmet, "; ")))
	}
	if !a.ack {
		return nil, &WarnError{Warnings: warnings, Unmet: lists}
	}
	if a.warned != nil {
		*a.warned = append(*a.warned, warnings...)
	}
	return events, nil
}

func askExtensions(ctx context.Context, tx RuleFacts, a stepsAsk, st ruleStep, reads *ruleReads) ([]RuleAnswer, error) {
	s := tx.Extensions()
	if s == nil || st.simple || !s.Wants(st.state.Project) {
		return nil, nil
	}
	return s.Ask(&RuleEvent{Name: st.event, Task: a.task, Who: a.who, By: ByOf(ctx), State: st.state, From: st.from, To: st.to,
		Comment: a.comment, Sprint: st.sprint, Why: st.why, ctx: ctx, tx: tx, reads: reads})
}

func UnmetOf(err error) []UnmetList {
	var we *WarnError
	if errors.As(err, &we) {
		return we.Unmet
	}
	return nil
}

func WarnsOf(err error) []string {
	var we *WarnError
	if errors.As(err, &we) {
		return we.Warnings
	}
	return nil
}
