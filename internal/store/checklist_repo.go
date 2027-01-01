package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/menkar-dev/doska/internal/issue"
)

type checklistField struct {
	key, name string
	rest      map[string]json.RawMessage
	Projects  map[string]ChecklistCfg
	raw       map[string]json.RawMessage // project records as stored, so that unknown keys survive
	stale     bool                       // config still holds an item template of the former model
}

func LoadChecklistFields(ctx context.Context, q Querier) (map[string]*checklistField, error) {
	fs, _, err := loadFields(ctx, q)
	return fs, err
}

// One query for both kinds: a list read asks for the definitions once.
func loadFields(ctx context.Context, q Querier) (map[string]*checklistField, []issue.FieldDef, error) {
	m, _ := ctx.Value(fieldMemoKey{}).(*fieldMemo)
	if m == nil {
		return readFields(ctx, q)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.loaded {
		lists, defs, err := readFields(ctx, q)
		if err != nil {
			return nil, nil, err
		}
		m.lists, m.defs, m.loaded = lists, defs, true
	}
	return m.lists, m.defs, nil
}

type fieldMemoKey struct{}

type fieldMemo struct {
	mu     sync.Mutex
	loaded bool
	lists  map[string]*checklistField
	defs   []issue.FieldDef
}

// WithFieldMemo makes one page read the field definitions once; only for a request that does not change them.
func WithFieldMemo(ctx context.Context) context.Context {
	return context.WithValue(ctx, fieldMemoKey{}, &fieldMemo{})
}

func readFields(ctx context.Context, q Querier) (map[string]*checklistField, []issue.FieldDef, error) {
	rows, err := q.QueryContext(ctx, `SELECT key, name, type, config, pos, archived_at IS NOT NULL FROM fields WHERE type <> 'settings' ORDER BY pos, key`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := map[string]*checklistField{}
	var values []issue.FieldDef
	for rows.Next() {
		f := &checklistField{Projects: map[string]ChecklistCfg{}}
		var typ, cfg string
		var pos int
		var archived bool
		if err := rows.Scan(&f.key, &f.name, &typ, &cfg, &pos, &archived); err != nil {
			return nil, nil, err
		}
		if typ != issue.TypeChecklist {
			d, err := fieldDef(f.key, f.name, typ, cfg, pos, archived)
			if err != nil {
				return nil, nil, err
			}
			values = append(values, d)
			continue
		}
		if archived {
			continue
		}
		if err := json.Unmarshal([]byte(cfg), &f.rest); err != nil {
			return nil, nil, fmt.Errorf("fields.config of %s: %w", f.key, err)
		}
		if raw, ok := f.rest["projects"]; ok {
			if err := json.Unmarshal(raw, &f.Projects); err != nil {
				return nil, nil, fmt.Errorf("fields.config of %s: %w", f.key, err)
			}
			if err := json.Unmarshal(raw, &f.raw); err != nil {
				return nil, nil, fmt.Errorf("fields.config of %s: %w", f.key, err)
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
	return out, values, rows.Err()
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

type checklistRepo struct {
	q     Querier
	known *fieldCache // nil outside a write
}

func (t checklistRepo) ChecklistFields(ctx context.Context, project string) (map[string]issue.ChecklistView, error) {
	known := t.known
	if known == nil {
		known = &fieldCache{}
	}
	if err := known.load(ctx, t.q); err != nil {
		return nil, err
	}
	return checklistViews(known.lists, project), nil
}

func (t checklistRepo) ChecklistItems(ctx context.Context, custom, field string) ([]issue.ChecklistItemState, error) {
	cm, err := issue.ParseCustom(custom)
	if err != nil {
		return nil, err
	}
	return issue.ItemsOf(cm, field)
}
