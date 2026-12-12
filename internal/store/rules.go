package store

// Проверки переходов по чеклистам DoR/DoD — один вызов в updateTx, чтобы UI, REST, MCP, Bulk,
// Plan и ApplyCommand получали её без отдельных путей.

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// checklistComplete возвращает тексты неотмеченных пунктов; requiredOnly — только обязательные.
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

// transitionRule — какой список проверяется и на какой смене категории.
type transitionRule struct {
	field, label, validator string
	applies                 func(from, to string) bool
}

// Отменённая задача не проверяется ни там, ни там; переход внутри одной категории — тоже.
// Возврат из cancelled в работу — не «выход из Backlog»: DoR на нём не срабатывает.
var transitionRules = []transitionRule{
	{FieldDoR, "DoR", "checklist_complete", func(from, to string) bool {
		return from == "backlog" && to != "backlog" && to != "cancelled"
	}},
	{FieldDoD, "DoD", "checklist_complete", func(from, to string) bool {
		return to == "done" && from != "done"
	}},
}

// ruleHit — список с неотмеченными обязательными пунктами.
type ruleHit struct {
	field, label string
	unmet        []string
}

// UnmetList — неотмеченные обязательные пункты одного списка, структурой: клиенту не нужно
// разбирать строку warnings (текст пункта может содержать «; »).
type UnmetList struct {
	Field string   `json:"field"`
	Label string   `json:"label"`
	Items []string `json:"items"`
}

func (h ruleHit) String() string { return h.label + ": " + strings.Join(h.unmet, "; ") }

// WarnError — переход требует подтверждения (режим warn без ack_warnings). Отвечает 409.
type WarnError struct {
	Warnings []string
	Unmet    []UnmetList
}

func (e *WarnError) Error() string { return e.Text(i18n.LangEN) }

// Text — предупреждения и что делать на языке запроса.
func (e *WarnError) Text(lang string) string {
	return i18n.Tr(lang, "err.rules.warn", strings.Join(e.Warnings, " | "))
}

func (e *WarnError) Code() string { return "err.rules.warn" }

func (e *WarnError) Is(target error) bool { return target == i18n.ErrConflict }

// evalTransitionRules читает настройку списков только при смене категории и только для
// включённых списков с режимом не none: проект с выключенными списками ничего не получает.
func evalTransitionRules(q Querier, project, custom, from, to string) (block, warn []ruleHit, err error) {
	if from == to {
		return nil, nil, nil
	}
	var active []transitionRule
	for _, r := range transitionRules {
		if r.applies(from, to) {
			active = append(active, r)
		}
	}
	if len(active) == 0 {
		return nil, nil, nil
	}
	fs, err := LoadChecklistFields(q)
	if err != nil {
		return nil, nil, err
	}
	var cm map[string]json.RawMessage
	for _, r := range active {
		f := fs[r.field]
		if f == nil {
			continue
		}
		c := f.cfg(project)
		if !c.Enabled || c.Mode == "none" {
			continue
		}
		if cm == nil {
			if cm, err = parseCustom(custom); err != nil {
				return nil, nil, err
			}
		}
		items, err := itemsOf(cm, r.field)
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

// checkTransition применяет итог правил к переходу: block — отказ 400, warn без ack
// — WarnError, с ack — события журнала и список для ответа.
func checkTransition(q Querier, ack bool, warned *[]string, project, custom, from, to string, handle any) ([]i18n.M, error) {
	block, warn, err := evalTransitionRules(q, project, custom, from, to)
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
	if len(warn) == 0 {
		return nil, nil
	}
	var warnings []string
	var events []i18n.M
	var lists []UnmetList
	for _, h := range warn {
		warnings = append(warnings, h.String())
		lists = append(lists, UnmetList{Field: h.field, Label: h.label, Items: h.unmet})
		events = append(events, ev("ev.moved_unmet", h.label, strings.Join(h.unmet, "; ")))
	}
	if !ack {
		return nil, &WarnError{Warnings: warnings, Unmet: lists}
	}
	if warned != nil {
		*warned = append(*warned, warnings...)
	}
	return events, nil
}

// unmetOfErr — то же структурой.
func unmetOfErr(err error) []UnmetList {
	var we *WarnError
	if errors.As(err, &we) {
		return we.Unmet
	}
	return nil
}

// warnsOf достаёт предупреждения из ошибки задачи пакета.
func warnsOf(err error) []string {
	var we *WarnError
	if errors.As(err, &we) {
		return we.Warnings
	}
	return nil
}
