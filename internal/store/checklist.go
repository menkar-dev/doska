package store

// Чеклисты DoR/DoD: два поля типа checklist в таблице fields. Проект только
// включает список и задаёт режим (fields.config по проектам); пункты пишутся в
// каждой задаче свои — tasks.custom[поле] = [пункты].

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

const (
	FieldDoR = issue.FieldDoR
	FieldDoD = issue.FieldDoD
)

// Типы настройки, пунктов и правок списков — в internal/issue: на них держатся правила правки и переходов.
type (
	ChecklistCfg       = issue.ChecklistCfg
	ChecklistItemState = issue.ChecklistItemState
	ChecklistOps       = issue.ChecklistOps
	ChecklistNew       = issue.ChecklistNew
	ChecklistEdit      = issue.ChecklistEdit
	ChecklistMove      = issue.ChecklistMove
)

// ChecklistView — настройка вместе с именем поля, как её отдают GET и MCP.
type ChecklistView = issue.ChecklistView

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

type checklistField struct {
	key, name string
	rest      map[string]json.RawMessage // всё в config, кроме projects
	Projects  map[string]ChecklistCfg
	raw       map[string]json.RawMessage // записи проектов как лежат: незнакомые ключи не теряем
	stale     bool                       // в config остался шаблон пунктов прежней модели
}

func LoadChecklistFields(ctx context.Context, q Querier) (map[string]*checklistField, error) {
	rows, err := q.QueryContext(ctx, `SELECT key, name, config FROM fields WHERE type = 'checklist' AND archived_at IS NULL ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]*checklistField{}
	for rows.Next() {
		f := &checklistField{Projects: map[string]ChecklistCfg{}}
		var cfg string
		if err := rows.Scan(&f.key, &f.name, &cfg); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(cfg), &f.rest); err != nil {
			return nil, fmt.Errorf("fields.config of %s: %w", f.key, err)
		}
		if raw, ok := f.rest["projects"]; ok {
			if err := json.Unmarshal(raw, &f.Projects); err != nil {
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
	c, ok := f.Projects[project]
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
	f.Projects[project] = c
	return nil
}

func (f *checklistField) save(ctx context.Context, tx *sql.Tx) error {
	m := map[string]any{"projects": f.raw}
	for k, v := range f.rest {
		m[k] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE fields SET config = ? WHERE key = ?`, string(b), f.key)
	return err
}

func SortedKeys[V any](m map[string]V) []string {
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
	if err := projectExists(ctx, s.DB, project); err != nil {
		return nil, err
	}
	fs, err := LoadChecklistFields(ctx, s.DB)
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

func projectExists(ctx context.Context, q Querier, key string) error {
	var one int
	err := q.QueryRowContext(ctx, `SELECT 1 FROM projects WHERE key = ?`, key).Scan(&one)
	if err == sql.ErrNoRows {
		return i18n.NotFound("err.nf.project", key)
	}
	return err
}

// decorateChecklists добавляет в JSON задач блоки fields.cf_* — только для списков, включённых
// в проекте задачи. Проект с обоими выключенными JSON не меняет.
func (s *Store) decorateChecklists(ctx context.Context, q Querier, tasks []*Task) error {
	fs, err := LoadChecklistFields(ctx, q)
	if err != nil {
		return err
	}
	on := false
	for _, f := range fs {
		for _, c := range f.Projects {
			on = on || c.Enabled
		}
	}
	if !on {
		return nil
	}
	for _, t := range tasks {
		var custom map[string]json.RawMessage
		for _, k := range SortedKeys(fs) {
			if !fs[k].cfg(t.Project).Enabled {
				continue
			}
			if custom == nil {
				if custom, err = issue.ParseCustom(t.Custom); err != nil {
					return err
				}
			}
			items, err := issue.ItemsOf(custom, k)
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

// dropChecklistProject убирает настройку проекта из обоих полей: новый проект с тем же ключом
// не должен унаследовать включённый список.
func dropChecklistProject(ctx context.Context, tx *sql.Tx, project string) error {
	fs, err := LoadChecklistFields(ctx, tx)
	if err != nil {
		return err
	}
	for _, f := range fs {
		if _, ok := f.raw[project]; !ok {
			continue
		}
		delete(f.raw, project)
		if err := f.save(ctx, tx); err != nil {
			return err
		}
	}
	return nil
}

// DropChecklistTemplates убирает из настроек проектов шаблоны пунктов прежней
// модели (они лежали там раньше, в том числе посев TRACKER).
func (s *Store) DropChecklistTemplates(ctx context.Context) error {
	return s.Write(ctx, func(tx *sql.Tx) error {
		fs, err := LoadChecklistFields(ctx, tx)
		if err != nil {
			return err
		}
		for _, f := range fs {
			if f.stale {
				if err := f.save(ctx, tx); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
