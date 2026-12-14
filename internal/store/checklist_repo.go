package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/menkar-dev/doska/internal/issue"
)

// Репозиторий списков DoR/DoD: настройка лежит в fields.config, пункты — в tasks.custom (читаются правилами issue).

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

// checklistRepo — чтения настройки и пунктов списков для правил переходов (rules.go); q — запросчик единицы работы.
type checklistRepo struct{ q Querier }

// ChecklistFields читает настройку обоих списков в проекте.
func (t checklistRepo) ChecklistFields(ctx context.Context, project string) (map[string]issue.ChecklistView, error) {
	fs, err := LoadChecklistFields(ctx, t.q)
	if err != nil {
		return nil, err
	}
	return checklistViews(fs, project), nil
}

// ChecklistItems читает пункты поля из custom задачи.
func (t checklistRepo) ChecklistItems(ctx context.Context, custom, field string) ([]issue.ChecklistItemState, error) {
	cm, err := issue.ParseCustom(custom)
	if err != nil {
		return nil, err
	}
	return issue.ItemsOf(cm, field)
}
