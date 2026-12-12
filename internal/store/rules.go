package store

// Правила переходов по чеклистам DoR/DoD живут в internal/issue (CheckTransition); здесь —
// типы отказов для адаптеров и чтение настройки списков, на котором правила держатся.

import (
	"github.com/menkar-dev/doska/internal/issue"
)

type (
	UnmetList = issue.UnmetList
	WarnError = issue.WarnError
)

// ChecklistCfg читает настройку поля в проекте.
func (t issueTx) ChecklistCfg(field, project string) (issue.ChecklistCfg, bool, error) {
	fs, err := LoadChecklistFields(t.tx)
	if err != nil {
		return issue.ChecklistCfg{}, false, err
	}
	f := fs[field]
	if f == nil {
		return issue.ChecklistCfg{}, false, nil
	}
	return f.cfg(project), true, nil
}

// ChecklistItems читает пункты поля из custom задачи.
func (t issueTx) ChecklistItems(custom, field string) ([]issue.ChecklistItemState, error) {
	cm, err := parseCustom(custom)
	if err != nil {
		return nil, err
	}
	return itemsOf(cm, field)
}
