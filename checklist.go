package main

// Чеклисты DoR/DoD (DOSKA-153, часть 1 из DOSKA-89): два поля типа checklist в таблице fields.
// Шаблон, переключатель и режим лежат в fields.config по проектам, галочки — в tasks.custom.
// Проверки переходов — следующая часть: здесь режим только хранится.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

const (
	fieldDoR = "cf_dor"
	fieldDoD = "cf_dod"

	checklistMaxItems = 30
	checklistMaxText  = 200
	checklistMaxID    = 64
)

// id пункта — постоянный ключ в tasks.custom, поэтому узкий алфавит.
var reChecklistID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ChecklistItem — пункт шаблона.
type ChecklistItem struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Required bool   `json:"required"`
}

// ChecklistCfg — настройка списка в проекте. Проект без записи — выключен, режим none.
type ChecklistCfg struct {
	Enabled bool            `json:"enabled"`
	Mode    string          `json:"mode"` // none | warn | block
	Items   []ChecklistItem `json:"items"`
}

// ChecklistView — настройка вместе с именем поля, как её отдают GET и MCP.
type ChecklistView struct {
	Name string `json:"name"`
	ChecklistCfg
}

// ChecklistItemState — пункт на карточке: текст берётся из шаблона, отметка — из задачи.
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

// ChecklistOps — правка отметок одного поля: PATCH /api/tasks/{id} {"fields": {"cf_dod": {...}}}.
type ChecklistOps struct {
	Check   []string `json:"check"`
	Uncheck []string `json:"uncheck"`
}

type tick struct {
	Done bool   `json:"done"`
	By   string `json:"by"`
	At   string `json:"at"`
}

type checklistField struct {
	key, name string
	rest      map[string]json.RawMessage // всё в config, кроме projects
	projects  map[string]ChecklistCfg
	raw       map[string]json.RawMessage // записи проектов как лежат: незнакомые ключи не теряем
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
	if !ok {
		return ChecklistCfg{Mode: "none", Items: []ChecklistItem{}}
	}
	if c.Mode == "" {
		c.Mode = "none"
	}
	if c.Items == nil {
		c.Items = []ChecklistItem{}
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
	for k, v := range map[string]any{"enabled": c.Enabled, "mode": c.Mode, "items": c.Items} {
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
	if c.Items == nil {
		c.Items = []ChecklistItem{}
	}
	if len(c.Items) > checklistMaxItems {
		return invalid("%s: %d items, at most %d allowed", key, len(c.Items), checklistMaxItems)
	}
	if c.Enabled && len(c.Items) == 0 {
		return invalid("%s: enabled with no items — add at least one item or leave it off", key)
	}
	seen := map[string]bool{}
	for i := range c.Items {
		it := &c.Items[i]
		it.ID, it.Text = strings.TrimSpace(it.ID), strings.TrimSpace(it.Text)
		switch {
		case it.ID == "":
			return invalid("%s: item %d has an empty id", key, i+1)
		case !reChecklistID.MatchString(it.ID):
			return invalid("%s: item id %q — lowercase Latin letters, digits, - _; up to 64 characters, starts with a letter or digit", key, it.ID)
		case seen[it.ID]:
			return invalid("%s: duplicate item id %q", key, it.ID)
		case it.Text == "":
			return invalid("%s: item %q has an empty text", key, it.ID)
		case len([]rune(it.Text)) > checklistMaxText:
			return invalid("%s: item %q text is longer than %d characters", key, it.ID, checklistMaxText)
		}
		seen[it.ID] = true
	}
	return nil
}

// SetChecklists заменяет настройку перечисленных полей проекта; неупомянутые остаются как были.
func (s *Store) SetChecklists(ctx context.Context, project string, in map[string]ChecklistCfg, author string) (map[string]ChecklistView, error) {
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
			if err := s.audit(tx, author, "checklist "+k, fmt.Sprintf("project %s: enabled=%v, mode=%s, %d items", project, c.Enabled, c.Mode, len(c.Items))); err != nil {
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

func ticksOf(custom map[string]json.RawMessage, key string) (map[string]tick, error) {
	m := map[string]tick{}
	if raw, ok := custom[key]; ok {
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, fmt.Errorf("tasks.custom.%s: %w", key, err)
		}
	}
	return m, nil
}

// decorateChecklists добавляет в JSON задач блоки fields.cf_* — только для списков, включённых
// в проекте задачи. Проект с обоими выключенными JSON не меняет.
func (s *Store) decorateChecklists(tasks []*Task) error {
	fs, err := loadChecklistFields(s.db)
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
			c := fs[k].cfg(t.Project)
			if !c.Enabled {
				continue
			}
			if custom == nil {
				if custom, err = parseCustom(t.Custom); err != nil {
					return err
				}
			}
			ticks, err := ticksOf(custom, k)
			if err != nil {
				return err
			}
			if t.Fields == nil {
				t.Fields = map[string]*ChecklistBlock{}
			}
			t.Fields[k] = checklistBlock(c, ticks)
		}
	}
	return nil
}

func checklistBlock(c ChecklistCfg, ticks map[string]tick) *ChecklistBlock {
	b := &ChecklistBlock{Items: make([]ChecklistItemState, 0, len(c.Items))}
	for _, it := range c.Items {
		tk := ticks[it.ID]
		b.Items = append(b.Items, ChecklistItemState{ID: it.ID, Text: it.Text, Required: it.Required, Done: tk.Done, By: tk.By, At: tk.At})
		b.Progress.Total++
		if tk.Done {
			b.Progress.Done++
		} else if it.Required {
			b.Progress.RequiredLeft++
		}
	}
	return b
}

// applyChecks применяет отметки к tasks.custom и возвращает новое значение и события журнала
// (по одному на отметку). Вызывается внутри updateTx: чтение и запись одной транзакцией
// под мьютексом записи, поэтому две отметки разных пунктов не затирают друг друга.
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
		c := f.cfg(project)
		if !c.Enabled {
			return "", nil, invalid("checklist %s is off in project %q", k, project)
		}
		texts := map[string]string{}
		for _, it := range c.Items {
			texts[it.ID] = it.Text
		}
		ticks, err := ticksOf(custom, k)
		if err != nil {
			return "", nil, err
		}
		both := map[string]bool{}
		for _, id := range op.Check {
			both[id] = true
		}
		for _, list := range [][]string{op.Check, op.Uncheck} {
			for _, id := range list {
				if _, ok := texts[id]; !ok {
					return "", nil, invalid("%s: no item with id %q in the template of project %q", k, id, project)
				}
			}
		}
		for _, id := range op.Uncheck {
			if both[id] {
				return "", nil, invalid("%s: item %q is both in check and uncheck", k, id)
			}
		}
		for _, id := range op.Check {
			if ticks[id].Done {
				continue
			}
			ticks[id] = tick{Done: true, By: author, At: at}
			events = append(events, fmt.Sprintf("%s: ☑ %s", f.name, texts[id]))
		}
		for _, id := range op.Uncheck {
			if !ticks[id].Done {
				continue
			}
			delete(ticks, id)
			events = append(events, fmt.Sprintf("%s: ☐ %s", f.name, texts[id]))
		}
		if len(ticks) == 0 {
			delete(custom, k)
			continue
		}
		raw, err := json.Marshal(ticks)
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

// Шаблон TRACKER из docs/dev-process-v1.md §3–4. Посев выключен и в режиме none: включает владелец.
var trackerSeed = map[string][]ChecklistItem{
	fieldDoR: {
		{ID: "ac-checkable", Text: "Acceptance criteria are checkable items", Required: true},
		{ID: "platform-epic-sp", Text: "Platform label, epic and estimate in SP are set", Required: true},
		{ID: "spec-link", Text: "Spec link, or «no spec impact» stated"},
		{ID: "blocked-by", Text: "Dependencies are linked as blocked_by"},
		{ID: "owner-decisions", Text: "Owner decisions needed are received"},
		{ID: "test-plan", Text: "Test plan line: which tests and where"},
	},
	fieldDoD: {
		{ID: "review-clean", Text: "Review passed: the last report has no BLOCKER or SHOULD-FIX", Required: true},
		{ID: "tests-green", Text: "Tests are green, with numbers from the XML", Required: true},
		{ID: "autotests-added", Text: "Autotests for the new behaviour are added"},
		{ID: "docs-updated", Text: "Spec and docs are updated in the same task"},
		{ID: "merged-deployed", Text: "Merged by the lead; deployed if the deploy is part of the task"},
		{ID: "device-check-split", Text: "Real-device check is split out into its own card"},
		{ID: "card-evidence", Text: "Card has commits, version and test numbers"},
	},
}

// SeedTrackerChecklists кладёт шаблон в проект TRACKER, если такой проект есть, а настройки списка в
// нём ещё нет. Повторный вызов и правки владельца не затрагивает.
func (s *Store) SeedTrackerChecklists(ctx context.Context) error {
	const project = "tracker"
	if projectExists(s.db, project) != nil {
		return nil
	}
	fs, err := loadChecklistFields(s.db)
	if err != nil {
		return err
	}
	in := map[string]ChecklistCfg{}
	for k, items := range trackerSeed {
		if f := fs[k]; f != nil {
			if _, ok := f.raw[project]; !ok {
				in[k] = ChecklistCfg{Mode: "none", Items: items}
			}
		}
	}
	if len(in) == 0 {
		return nil
	}
	_, err = s.SetChecklists(ctx, project, in, "doska")
	return err
}
