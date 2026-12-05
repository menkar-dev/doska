package main

// Проверки переходов по чеклистам DoR/DoD (DOSKA-154). Один вызов — в updateTx после отметок
// запроса: так UI, REST, MCP, Bulk/BulkEdit, Plan и ApplyCommand получают её без отдельных путей.
// Каталог валидаторов — крошечная карта по имени; DOSKA-103 заменит её таблицей правил.

import (
	"encoding/json"
	"errors"
	"strings"
)

// checklistComplete возвращает тексты неотмеченных пунктов; requiredOnly — только обязательные.
func checklistComplete(c ChecklistCfg, ticks map[string]tick, requiredOnly bool) []string {
	var unmet []string
	for _, it := range c.Items {
		if (it.Required || !requiredOnly) && !ticks[it.ID].Done {
			unmet = append(unmet, it.Text)
		}
	}
	return unmet
}

var validators = map[string]func(ChecklistCfg, map[string]tick, bool) []string{
	"checklist_complete": checklistComplete,
}

// transitionRule — какой список проверяется и на какой смене категории.
type transitionRule struct {
	field, label, validator string
	applies                 func(from, to string) bool
}

// Отменённая задача не проверяется ни там, ни там; переход внутри одной категории — тоже.
// Возврат из cancelled в работу не «выход из Backlog»: DoR на нём не срабатывает (зафиксировано тестом).
var transitionRules = []transitionRule{
	{fieldDoR, "DoR", "checklist_complete", func(from, to string) bool {
		return from == "backlog" && to != "backlog" && to != "cancelled"
	}},
	{fieldDoD, "DoD", "checklist_complete", func(from, to string) bool {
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

func (e *WarnError) Error() string {
	return "unmet checklist items (mode warn): " + strings.Join(e.Warnings, " | ") +
		" — repeat with ack_warnings=true to move anyway"
}

func (e *WarnError) Is(target error) bool { return target == ErrConflict }

// evalTransitionRules читает настройку списков только при смене категории и только для
// включённых списков с режимом не none: проект с выключенными списками ничего не получает.
func evalTransitionRules(q querier, project, custom, from, to string) (block, warn []ruleHit, err error) {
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
	fs, err := loadChecklistFields(q)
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
		ticks, err := ticksOf(cm, r.field)
		if err != nil {
			return nil, nil, err
		}
		unmet := validators[r.validator](c, ticks, true)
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

// checkTransition применяет итог правил к переходу: block — отказ 400, warn без ack — WarnError,
// с ack — события журнала и список для ответа. Возвращает события, которые надо дописать задаче.
func checkTransition(q querier, ack bool, warned *[]string, project, custom, from, to, handle string) ([]string, error) {
	block, warn, err := evalTransitionRules(q, project, custom, from, to)
	if err != nil {
		return nil, err
	}
	if len(block) > 0 {
		parts := make([]string, len(block))
		for i, h := range block {
			parts[i] = h.String()
		}
		return nil, invalid("%s: required checklist items are not checked — %s", handle, strings.Join(parts, " | "))
	}
	if len(warn) == 0 {
		return nil, nil
	}
	var warnings, events []string
	var lists []UnmetList
	for _, h := range warn {
		warnings = append(warnings, h.String())
		lists = append(lists, UnmetList{Field: h.field, Label: h.label, Items: h.unmet})
		events = append(events, "Moved with unmet "+h.label+": "+strings.Join(h.unmet, "; "))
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

// jqlChecklist — условие по списку: met (все обязательные пункты отмечены), unmet (список включён и не met),
// IS EMPTY (в проекте задачи список выключен). Настройка читается при разборе запроса, поэтому
// условие — по включённым проектам: в проекте с выключенным списком задача никогда не met.
func jqlChecklist(field string) jqlFieldFn {
	return func(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
		if err := eqOnly(name, op, pos); err != nil {
			return "", nil, err
		}
		fs, err := loadChecklistFields(c.q)
		if err != nil {
			return "", nil, err
		}
		var on, met []string
		var onArgs, metArgs []any
		if f := fs[field]; f != nil {
			for _, p := range sortedKeys(f.projects) {
				cfg := f.projects[p]
				if !cfg.Enabled {
					continue
				}
				on, onArgs = append(on, "t.project = ?"), append(onArgs, p)
				cond := "t.project = ?"
				for _, it := range cfg.Items {
					if it.Required {
						cond += " AND " + c.d.tickDone(field, it.ID)
					}
				}
				met, metArgs = append(met, "("+cond+")"), append(metArgs, p)
			}
		}
		anyOn, anyMet := "1 = 0", "1 = 0"
		if len(on) > 0 {
			anyOn, anyMet = "("+strings.Join(on, " OR ")+")", "("+strings.Join(met, " OR ")+")"
		}
		if op == "empty" || op == "not empty" {
			return emptyCond(op, jqlNot(anyOn)), onArgs, nil
		}
		return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
			switch strings.ToLower(v.s) {
			case "met":
				return anyMet, metArgs, nil
			case "unmet":
				return "(" + anyOn + " AND " + jqlNot(anyMet) + ")", append(append([]any{}, onArgs...), metArgs...), nil
			}
			return "", nil, jqlErr(v.pos, "%s: met or unmet, not %q", name, v.s)
		})
	}
}
