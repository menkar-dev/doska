package issue

// Списки DoR/DoD: типы, которыми правка и правила переходов говорят с хранилищем.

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
