package store

// Items of custom lists live in tasks.custom[field]; a project only turns a list on and sets its mode.

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"

	"github.com/menkar-dev/doska/internal/issue"
)

const (
	FieldDoR = issue.FieldDoR
	FieldDoD = issue.FieldDoD
)

type (
	ChecklistCfg       = issue.ChecklistCfg
	ChecklistItemState = issue.ChecklistItemState
	ChecklistOps       = issue.ChecklistOps
	ChecklistNew       = issue.ChecklistNew
	ChecklistEdit      = issue.ChecklistEdit
	ChecklistMove      = issue.ChecklistMove
)

type ChecklistView = issue.ChecklistView

type ChecklistProgress = issue.ChecklistProgress

type ChecklistBlock = issue.ChecklistBlock

func SortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func checklistViews(fs map[string]*checklistField, project string) map[string]ChecklistView {
	out := map[string]ChecklistView{}
	for k, f := range fs {
		_, explicit := f.Projects[project]
		out[k] = ChecklistView{Name: f.name, ChecklistCfg: f.cfg(project), Explicit: explicit}
	}
	return out
}

// A project with both lists off leaves the JSON unchanged.
func decorateChecklists(ctx context.Context, q Querier, tasks []*Task) error {
	fs, values, err := loadFields(ctx, q)
	if err != nil {
		return err
	}
	if err := decorateValues(ctx, q, tasks, values); err != nil {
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

// Item templates of the former model were kept in the project settings.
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
