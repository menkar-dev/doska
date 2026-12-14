package store

// Правила переходов по чеклистам DoR/DoD живут в internal/issue (CheckTransition); здесь —
// типы отказов для адаптеров и чтение настройки списков, на котором правила держатся.

import (
	"context"
	"github.com/menkar-dev/doska/internal/issue"
)

type (
	UnmetList = issue.UnmetList
	WarnError = issue.WarnError
)

// ChecklistFields читает настройку обоих списков в проекте.
func (t issueTx) ChecklistFields(ctx context.Context, project string) (map[string]issue.ChecklistView, error) {
	fs, err := LoadChecklistFields(ctx, t.tx)
	if err != nil {
		return nil, err
	}
	return checklistViews(fs, project), nil
}

// ChecklistItems читает пункты поля из custom задачи.
func (t issueTx) ChecklistItems(ctx context.Context, custom, field string) ([]issue.ChecklistItemState, error) {
	cm, err := issue.ParseCustom(custom)
	if err != nil {
		return nil, err
	}
	return issue.ItemsOf(cm, field)
}
