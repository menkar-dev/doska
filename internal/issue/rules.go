package issue

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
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

type transitionRule struct {
	field, label, validator string
	applies                 func(from, to string) bool
}

// Отменённая не проверяется; возврат из cancelled в работу — не выход из Backlog, DoR не срабатывает.
var transitionRules = []transitionRule{
	{FieldDoR, "DoR", "checklist_complete", func(from, to string) bool {
		return from == "backlog" && to != "backlog" && to != "cancelled"
	}},
	{FieldDoD, "DoD", "checklist_complete", func(from, to string) bool {
		return to == "done" && from != "done"
	}},
}

type ruleHit struct {
	field, label string
	unmet        []string
}

// Структурой: в тексте пункта может быть «; ».
type UnmetList struct {
	Field string   `json:"field"`
	Label string   `json:"label"`
	Items []string `json:"items"`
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
		hit := ruleHit{field: r.field, label: r.label, unmet: unmet}
		if c.Mode == "block" {
			block = append(block, hit)
		} else {
			warn = append(warn, hit)
		}
	}
	return block, warn, nil
}

// block — 400, warn без ack — WarnError.
// ask is nil when no extension has a say.
func CheckTransition(ctx context.Context, l Lists, ack bool, warned *[]string, project, custom, from, to string, handle any, ask *ruleCall) ([]i18n.M, error) {
	block, warn, err := evalTransitionRules(ctx, l, project, custom, from, to)
	if err != nil {
		return nil, err
	}
	if len(block) > 0 {
		parts := make([]string, len(block))
		for i, h := range block {
			parts[i] = h.String()
		}
		return nil, i18n.Invalid("err.rules.unmet", handle, strings.Join(parts, " | "))
	}
	var events []i18n.M
	var refused []RuleRefusal
	if ask != nil {
		answers, err := ask.move.answers(ctx, ask.tx, ask.session)
		if err != nil {
			return nil, err
		}
		for _, a := range answers {
			switch {
			case a.Kind == RuleRefuse:
				refused = append(refused, RuleRefusal{Name: a.Name, Text: a.Text})
			case a.Kind == RuleBroken && a.Strict:
				refused = append(refused, RuleRefusal{Name: a.Name, Text: Ev("ev.ext_strict", a.Reason)})
			case a.Kind == RuleBroken:
				events = append(events, Ev("ev.ext_broke", a.Name, a.Reason))
			case a.Kind == RuleWarn:
				warn = append(warn, ruleHit{field: "ext:" + a.ID, label: a.Name, unmet: []string{a.Text}})
			}
		}
		if len(refused) > 0 {
			return nil, &RefusedError{Handle: handle, To: ask.move.to.Label, Simple: ask.move.simple, List: refused}
		}
	}
	if len(warn) == 0 {
		return events, nil
	}
	var warnings []string
	var lists []UnmetList
	for _, h := range warn {
		warnings = append(warnings, h.String())
		lists = append(lists, UnmetList{Field: h.field, Label: h.label, Items: h.unmet})
		key := "ev.moved_unmet"
		if strings.HasPrefix(h.field, "ext:") {
			key = "ev.ext_warned"
		}
		events = append(events, Ev(key, h.label, strings.Join(h.unmet, "; ")))
	}
	if !ack {
		return nil, &WarnError{Warnings: warnings, Unmet: lists}
	}
	if warned != nil {
		*warned = append(*warned, warnings...)
	}
	return events, nil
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

type ruleCall struct {
	tx      RuleFacts
	session RuleSession
	move    *moveAsk
}

func askRules(tx RuleFacts, m *moveAsk) *ruleCall {
	s := tx.Extensions()
	if s == nil || !s.Wants(m.state.Project) {
		return nil
	}
	return &ruleCall{tx, s, m}
}
