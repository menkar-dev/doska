package issue

// Списки DoR/DoD: типы, которыми правка и правила переходов говорят с хранилищем, и правка пунктов.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

const (
	checklistMaxItems = 30
	checklistMaxText  = 200
)

// ChecklistCfg — настройка списка в проекте. Проект без записи — выключен, режим none.
type ChecklistCfg struct {
	Enabled bool   `json:"enabled"`
	Mode    string `json:"mode"` // none | warn | block
}

// ChecklistItemState — пункт списка задачи, так же он и хранится в tasks.custom.
type ChecklistItemState struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Required bool   `json:"required"`
	Done     bool   `json:"done"`
	By       string `json:"by,omitempty"`
	At       string `json:"at,omitempty"`
}

// ChecklistOps — правка списка задачи: PATCH /api/tasks/{id} {"fields": {"cf_dod": {...}}}.
// Порядок применения: add, edit, check, uncheck, move, remove.
type ChecklistOps struct {
	Add     []ChecklistNew  `json:"add,omitempty"`
	Edit    []ChecklistEdit `json:"edit,omitempty"`
	Remove  []string        `json:"remove,omitempty"`
	Move    []ChecklistMove `json:"move,omitempty"`
	Check   []string        `json:"check,omitempty"`
	Uncheck []string        `json:"uncheck,omitempty"`
}

type ChecklistNew struct {
	Text     string `json:"text"`
	Required bool   `json:"required,omitempty"`
}

type ChecklistEdit struct {
	ID       string  `json:"id"`
	Text     *string `json:"text,omitempty"`
	Required *bool   `json:"required,omitempty"`
}

// ChecklistMove — новая позиция пункта, с нуля.
type ChecklistMove struct {
	ID string `json:"id"`
	To int    `json:"to"`
}

// ParseCustom разбирает tasks.custom; пустая строка — пустой объект.
func ParseCustom(raw string) (map[string]json.RawMessage, error) {
	m := map[string]json.RawMessage{}
	if strings.TrimSpace(raw) == "" {
		return m, nil
	}
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, fmt.Errorf("tasks.custom: %w", err)
	}
	return m, nil
}

// ItemsOf — пункты списка задачи. Прежний формат (объект отметок по шаблону) читается как пустой список.
func ItemsOf(custom map[string]json.RawMessage, key string) ([]ChecklistItemState, error) {
	raw, ok := custom[key]
	if !ok || !strings.HasPrefix(strings.TrimSpace(string(raw)), "[") {
		return []ChecklistItemState{}, nil
	}
	var items []ChecklistItemState
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("tasks.custom.%s: %w", key, err)
	}
	return items, nil
}

func newItemID() string {
	b := make([]byte, 4)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func checkItemText(k, text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", i18n.Invalid("err.checklist.empty_item", k)
	}
	if len([]rune(text)) > checklistMaxText {
		return "", i18n.Invalid("err.checklist.item_long", k, checklistMaxText)
	}
	return text, nil
}

// ApplyChecks применяет правки списков к tasks.custom и возвращает новое значение и события журнала.
// Поля идут по возрастанию ключа; at — метка отметки пункта.
func ApplyChecks(ctx context.Context, l Lists, project, customRaw string, ops map[string]ChecklistOps, author, at string) (string, []i18n.M, error) {
	custom, err := ParseCustom(customRaw)
	if err != nil {
		return "", nil, err
	}
	fs, err := l.ChecklistFields(ctx, project)
	if err != nil {
		return "", nil, err
	}
	var events []i18n.M
	for _, k := range slices.Sorted(maps.Keys(ops)) {
		f, known := fs[k]
		op := ops[k]
		if !known {
			return "", nil, i18n.Invalid("err.checklist.unknown_field", k, strings.Join(slices.Sorted(maps.Keys(fs)), ", "))
		}
		if !f.Enabled {
			return "", nil, i18n.Invalid("err.checklist.off", k, project)
		}
		items, err := ItemsOf(custom, k)
		if err != nil {
			return "", nil, err
		}
		find := func(id string) (int, error) {
			for i := range items {
				if items[i].ID == id {
					return i, nil
				}
			}
			return -1, i18n.Invalid("err.checklist.no_item", k, id)
		}
		for _, a := range op.Add {
			text, err := checkItemText(k, a.Text)
			if err != nil {
				return "", nil, err
			}
			items = append(items, ChecklistItemState{ID: newItemID(), Text: text, Required: a.Required})
			events = append(events, Ev("ev.cl_add", f.Name, text))
		}
		for _, e := range op.Edit {
			i, err := find(e.ID)
			if err != nil {
				return "", nil, err
			}
			if e.Text != nil {
				text, err := checkItemText(k, *e.Text)
				if err != nil {
					return "", nil, err
				}
				if text != items[i].Text {
					events = append(events, Ev("ev.cl_edit", f.Name, items[i].Text, text))
					items[i].Text = text
				}
			}
			if e.Required != nil && *e.Required != items[i].Required {
				items[i].Required = *e.Required
				mark := i18n.Key("ev.v.optional")
				if *e.Required {
					mark = i18n.Key("ev.v.required")
				}
				events = append(events, Ev("ev.cl_req", f.Name, items[i].Text, mark))
			}
		}
		both := map[string]bool{}
		for _, id := range op.Check {
			both[id] = true
		}
		for _, id := range op.Uncheck {
			if both[id] {
				return "", nil, i18n.Invalid("err.checklist.both", k, id)
			}
		}
		for _, id := range op.Check {
			i, err := find(id)
			if err != nil {
				return "", nil, err
			}
			if !items[i].Done {
				items[i].Done, items[i].By, items[i].At = true, author, at
				events = append(events, Ev("ev.cl_check", f.Name, items[i].Text))
			}
		}
		for _, id := range op.Uncheck {
			i, err := find(id)
			if err != nil {
				return "", nil, err
			}
			if items[i].Done {
				items[i].Done, items[i].By, items[i].At = false, "", ""
				events = append(events, Ev("ev.cl_uncheck", f.Name, items[i].Text))
			}
		}
		for _, id := range op.Remove {
			i, err := find(id)
			if err != nil {
				return "", nil, err
			}
			events = append(events, Ev("ev.cl_remove", f.Name, items[i].Text))
			items = append(items[:i], items[i+1:]...)
		}
		for _, m := range op.Move {
			i, err := find(m.ID)
			if err != nil {
				return "", nil, err
			}
			to := min(max(m.To, 0), len(items)-1)
			it := items[i]
			items = append(items[:i], items[i+1:]...)
			items = append(items[:to], append([]ChecklistItemState{it}, items[to:]...)...)
			if to != i {
				events = append(events, Ev("ev.cl_move", f.Name, it.Text))
			}
		}
		if len(items) > checklistMaxItems {
			return "", nil, i18n.Invalid("err.checklist.too_many", k, len(items), checklistMaxItems)
		}
		if len(items) == 0 {
			delete(custom, k)
			continue
		}
		raw, err := json.Marshal(items)
		if err != nil {
			return "", nil, err
		}
		custom[k] = raw
	}
	b, err := json.Marshal(custom)
	return string(b), events, err
}
