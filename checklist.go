package main

// Чеклисты DoR/DoD: два поля типа checklist в таблице fields. Проект только
// включает список и задаёт режим (fields.config по проектам); пункты пишутся в
// каждой задаче свои — tasks.custom[поле] = [пункты].

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

const (
	fieldDoR = "cf_dor"
	fieldDoD = "cf_dod"

	checklistMaxItems = 30
	checklistMaxText  = 200
)

// ChecklistCfg — настройка списка в проекте. Проект без записи — выключен, режим none.
type ChecklistCfg struct {
	Enabled bool   `json:"enabled"`
	Mode    string `json:"mode"` // none | warn | block
}

// ChecklistView — настройка вместе с именем поля, как её отдают GET и MCP.
type ChecklistView struct {
	Name string `json:"name"`
	ChecklistCfg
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

type ChecklistProgress struct {
	Done         int `json:"done"`
	Total        int `json:"total"`
	RequiredLeft int `json:"required_left"`
}

// ChecklistBlock — значение поля checklist в JSON задачи.
type ChecklistBlock struct {
	Items    []ChecklistItemState `json:"items"`
	Progress ChecklistProgress    `json:"progress"`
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

type checklistField struct {
	key, name string
	rest      map[string]json.RawMessage // всё в config, кроме projects
	projects  map[string]ChecklistCfg
	raw       map[string]json.RawMessage // записи проектов как лежат: незнакомые ключи не теряем
	stale     bool                       // в config остался шаблон пунктов прежней модели
}

func loadChecklistFields(q querier) (map[string]*checklistField, error) {
	rows, err := q.Query(`SELECT key, name, config FROM fields WHERE type = 'checklist' AND archived_at IS NULL ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*checklistField{}
	for rows.Next() {
		f := &checklistField{projects: map[string]ChecklistCfg{}}
		var cfg string
		if err := rows.Scan(&f.key, &f.name, &cfg); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(cfg), &f.rest); err != nil {
			return nil, fmt.Errorf("fields.config of %s: %w", f.key, err)
		}
		if raw, ok := f.rest["projects"]; ok {
			if err := json.Unmarshal(raw, &f.projects); err != nil {
				return nil, fmt.Errorf("fields.config of %s: %w", f.key, err)
			}
			if err := json.Unmarshal(raw, &f.raw); err != nil {
				return nil, fmt.Errorf("fields.config of %s: %w", f.key, err)
			}
			for p, r := range f.raw {
				var e map[string]json.RawMessage
				if json.Unmarshal(r, &e) == nil {
					if _, ok := e["items"]; ok {
						delete(e, "items")
						f.raw[p], _ = json.Marshal(e)
						f.stale = true
					}
				}
			}
			delete(f.rest, "projects")
		}
		if f.raw == nil {
			f.raw = map[string]json.RawMessage{}
		}
		out[f.key] = f
	}
	return out, rows.Err()
}

func (f *checklistField) cfg(project string) ChecklistCfg {
	c, ok := f.projects[project]
	if !ok || c.Mode == "" {
		c.Mode = "none"
	}
	return c
}

func (f *checklistField) set(project string, c ChecklistCfg) error {
	entry := map[string]json.RawMessage{}
	if old, ok := f.raw[project]; ok {
		if err := json.Unmarshal(old, &entry); err != nil {
			return err
		}
	}
	for k, v := range map[string]any{"enabled": c.Enabled, "mode": c.Mode} {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		entry[k] = b
	}
	b, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	f.raw[project] = b
	f.projects[project] = c
	return nil
}

func (f *checklistField) save(tx *sql.Tx) error {
	m := map[string]any{"projects": f.raw}
	for k, v := range f.rest {
		m[k] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE fields SET config = ? WHERE key = ?`, string(b), f.key)
	return err
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Checklists — настройка обоих списков проекта.
func (s *Store) Checklists(ctx context.Context, project string) (map[string]ChecklistView, error) {
	if project != "" && !canSee(ctx, project) {
		return nil, hiddenProject(project)
	}
	if err := projectExists(s.db, project); err != nil {
		return nil, err
	}
	fs, err := loadChecklistFields(s.db)
	if err != nil {
		return nil, err
	}
	return checklistViews(fs, project), nil
}

func checklistViews(fs map[string]*checklistField, project string) map[string]ChecklistView {
	out := map[string]ChecklistView{}
	for k, f := range fs {
		out[k] = ChecklistView{Name: f.name, ChecklistCfg: f.cfg(project)}
	}
	return out
}

func projectExists(q querier, key string) error {
	var one int
	err := q.QueryRow(`SELECT 1 FROM projects WHERE key = ?`, key).Scan(&one)
	if err == sql.ErrNoRows {
		return notFound("project %q", key)
	}
	return err
}

func validateChecklist(key string, c *ChecklistCfg) error {
	c.Mode = strings.TrimSpace(c.Mode)
	if c.Mode == "" {
		c.Mode = "none"
	}
	if c.Mode != "none" && c.Mode != "warn" && c.Mode != "block" {
		return invalid("%s: mode %q — expected none, warn or block", key, c.Mode)
	}
	return nil
}

// SetChecklists заменяет настройку перечисленных полей проекта; неупомянутые остаются как были.
func (s *Store) SetChecklists(ctx context.Context, project string, in map[string]ChecklistCfg, author string) (map[string]ChecklistView, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	var out map[string]ChecklistView
	err := s.write(ctx, func(tx *sql.Tx) error {
		if project == "" {
			return invalid("project key is required")
		}
		if err := projectExists(tx, project); err != nil {
			return err
		}
		if err := projectWritable(tx, project); err != nil {
			return err
		}
		fs, err := loadChecklistFields(tx)
		if err != nil {
			return err
		}
		for _, k := range sortedKeys(in) {
			f := fs[k]
			if f == nil {
				return invalid("unknown checklist field %q (have %s)", k, strings.Join(sortedKeys(fs), ", "))
			}
			c := in[k]
			if err := validateChecklist(k, &c); err != nil {
				return err
			}
			if err := f.set(project, c); err != nil {
				return err
			}
			if err := f.save(tx); err != nil {
				return err
			}
			if err := s.audit(tx, author, "checklist "+k, fmt.Sprintf("project %s: enabled=%v, mode=%s", project, c.Enabled, c.Mode)); err != nil {
				return err
			}
		}
		out = checklistViews(fs, project)
		return nil
	})
	return out, err
}

func parseCustom(raw string) (map[string]json.RawMessage, error) {
	m := map[string]json.RawMessage{}
	if strings.TrimSpace(raw) == "" {
		return m, nil
	}
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil, fmt.Errorf("tasks.custom: %w", err)
	}
	return m, nil
}

// itemsOf — пункты списка задачи. Прежний формат (объект отметок по шаблону) читается как пустой список.
func itemsOf(custom map[string]json.RawMessage, key string) ([]ChecklistItemState, error) {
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

// decorateChecklists добавляет в JSON задач блоки fields.cf_* — только для списков, включённых
// в проекте задачи. Проект с обоими выключенными JSON не меняет.
func (s *Store) decorateChecklists(q querier, tasks []*Task) error {
	fs, err := loadChecklistFields(q)
	if err != nil {
		return err
	}
	on := false
	for _, f := range fs {
		for _, c := range f.projects {
			on = on || c.Enabled
		}
	}
	if !on {
		return nil
	}
	for _, t := range tasks {
		var custom map[string]json.RawMessage
		for _, k := range sortedKeys(fs) {
			if !fs[k].cfg(t.Project).Enabled {
				continue
			}
			if custom == nil {
				if custom, err = parseCustom(t.Custom); err != nil {
					return err
				}
			}
			items, err := itemsOf(custom, k)
			if err != nil {
				return err
			}
			if t.Fields == nil {
				t.Fields = map[string]*ChecklistBlock{}
			}
			t.Fields[k] = checklistBlock(items)
		}
	}
	return nil
}

func checklistBlock(items []ChecklistItemState) *ChecklistBlock {
	b := &ChecklistBlock{Items: items}
	for _, it := range items {
		b.Progress.Total++
		if it.Done {
			b.Progress.Done++
		} else if it.Required {
			b.Progress.RequiredLeft++
		}
	}
	return b
}

func newItemID() string {
	b := make([]byte, 4)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func checkItemText(k, text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", invalid("%s: empty item text", k)
	}
	if len([]rune(text)) > checklistMaxText {
		return "", invalid("%s: item text is longer than %d characters", k, checklistMaxText)
	}
	return text, nil
}

// applyChecks применяет правки списков к tasks.custom и возвращает новое значение и события журнала.
// Вызывается внутри updateTx: чтение и запись одной транзакцией под мьютексом записи.
func applyChecks(q querier, project, customRaw string, ops map[string]ChecklistOps, author, at string) (string, []string, error) {
	custom, err := parseCustom(customRaw)
	if err != nil {
		return "", nil, err
	}
	fs, err := loadChecklistFields(q)
	if err != nil {
		return "", nil, err
	}
	var events []string
	for _, k := range sortedKeys(ops) {
		f, op := fs[k], ops[k]
		if f == nil {
			return "", nil, invalid("unknown checklist field %q (have %s)", k, strings.Join(sortedKeys(fs), ", "))
		}
		if !f.cfg(project).Enabled {
			return "", nil, invalid("checklist %s is off in project %q", k, project)
		}
		items, err := itemsOf(custom, k)
		if err != nil {
			return "", nil, err
		}
		find := func(id string) (int, error) {
			for i := range items {
				if items[i].ID == id {
					return i, nil
				}
			}
			return -1, invalid("%s: no item with id %q in this issue", k, id)
		}
		for _, a := range op.Add {
			text, err := checkItemText(k, a.Text)
			if err != nil {
				return "", nil, err
			}
			items = append(items, ChecklistItemState{ID: newItemID(), Text: text, Required: a.Required})
			events = append(events, fmt.Sprintf("%s: + %s", f.name, text))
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
					events = append(events, fmt.Sprintf("%s: %s → %s", f.name, items[i].Text, text))
					items[i].Text = text
				}
			}
			if e.Required != nil && *e.Required != items[i].Required {
				items[i].Required = *e.Required
				mark := "optional"
				if *e.Required {
					mark = "required"
				}
				events = append(events, fmt.Sprintf("%s: %s — %s", f.name, items[i].Text, mark))
			}
		}
		both := map[string]bool{}
		for _, id := range op.Check {
			both[id] = true
		}
		for _, id := range op.Uncheck {
			if both[id] {
				return "", nil, invalid("%s: item %q is both in check and uncheck", k, id)
			}
		}
		for _, id := range op.Check {
			i, err := find(id)
			if err != nil {
				return "", nil, err
			}
			if !items[i].Done {
				items[i].Done, items[i].By, items[i].At = true, author, at
				events = append(events, fmt.Sprintf("%s: ☑ %s", f.name, items[i].Text))
			}
		}
		for _, id := range op.Uncheck {
			i, err := find(id)
			if err != nil {
				return "", nil, err
			}
			if items[i].Done {
				items[i].Done, items[i].By, items[i].At = false, "", ""
				events = append(events, fmt.Sprintf("%s: ☐ %s", f.name, items[i].Text))
			}
		}
		for _, id := range op.Remove {
			i, err := find(id)
			if err != nil {
				return "", nil, err
			}
			events = append(events, fmt.Sprintf("%s: − %s", f.name, items[i].Text))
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
				events = append(events, fmt.Sprintf("%s: ↕ %s", f.name, it.Text))
			}
		}
		if len(items) > checklistMaxItems {
			return "", nil, invalid("%s: %d items, at most %d allowed", k, len(items), checklistMaxItems)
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

// dropChecklistProject убирает настройку проекта из обоих полей: новый проект с тем же ключом
// не должен унаследовать включённый список.
func dropChecklistProject(tx *sql.Tx, project string) error {
	fs, err := loadChecklistFields(tx)
	if err != nil {
		return err
	}
	for _, f := range fs {
		if _, ok := f.raw[project]; !ok {
			continue
		}
		delete(f.raw, project)
		if err := f.save(tx); err != nil {
			return err
		}
	}
	return nil
}

// DropChecklistTemplates убирает из настроек проектов шаблоны пунктов прежней
// модели (они лежали там раньше, в том числе посев TRACKER).
func (s *Store) DropChecklistTemplates(ctx context.Context) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		fs, err := loadChecklistFields(tx)
		if err != nil {
			return err
		}
		for _, f := range fs {
			if f.stale {
				if err := f.save(tx); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
