package issue

import (
	"context"
	"sort"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Настройки проекта: панель Backlog на доске и списки DoR/DoD. Пишет только администратор.

// BoardCfg — настройка доски одного проекта.
type BoardCfg struct {
	ShowBacklog    bool `json:"show_backlog"`
	CollapseGroups bool `json:"collapse_groups"`
}

// ChecklistView — настройка вместе с именем поля, как её отдают GET и MCP.
type ChecklistView struct {
	Name string `json:"name"`
	ChecklistCfg
}

// SettingsReads — чтения сценариев настроек проекта.
type SettingsReads interface {
	// ProjectExists — проект есть.
	ProjectExists(key string) (bool, error)
	// ChecklistFieldKeys — ключи полей-чеклистов по возрастанию.
	ChecklistFieldKeys() ([]string, error)
	// ChecklistViews — настройка обоих списков проекта.
	ChecklistViews(project string) (map[string]ChecklistView, error)
}

// SettingsWrites — записи сценариев настроек проекта.
type SettingsWrites interface {
	PutBoardSettings(project string, c BoardCfg) error
	// PutChecklist пишет настройку списка field в проекте; остальные поля проекта остаются как были.
	PutChecklist(field, project string, c ChecklistCfg) error
}

func requireProject(q SettingsReads, key string) error {
	ok, err := q.ProjectExists(key)
	if err != nil {
		return err
	}
	if !ok {
		return i18n.NotFound("err.nf.project", key)
	}
	return nil
}

func validateChecklist(key string, c *ChecklistCfg) error {
	c.Mode = strings.TrimSpace(c.Mode)
	if c.Mode == "" {
		c.Mode = "none"
	}
	if c.Mode != "none" && c.Mode != "warn" && c.Mode != "block" {
		return i18n.Invalid("err.checklist.mode", key, c.Mode)
	}
	return nil
}

// MergeBoard накладывает заданные поля на текущую настройку; не задано ни одно — отказ.
func MergeBoard(cur BoardCfg, show, collapse *bool) (BoardCfg, error) {
	if show == nil && collapse == nil {
		return cur, i18n.Invalid("err.settings.show_backlog")
	}
	if show != nil {
		cur.ShowBacklog = *show
	}
	if collapse != nil {
		cur.CollapseGroups = *collapse
	}
	return cur, nil
}

// SetBoardSettings показывает или прячет панель Backlog на доске проекта.
func SetBoardSettings(ctx context.Context, r AdminRepo, project string, c BoardCfg, author string) error {
	if err := r.RequireAdmin(ctx); err != nil {
		return err
	}
	return r.Write(ctx, func(tx AdminTx) error {
		if err := requireProject(tx, project); err != nil {
			return err
		}
		if err := CheckProjectWritable(tx, project); err != nil {
			return err
		}
		if err := tx.PutBoardSettings(project, c); err != nil {
			return err
		}
		if err := tx.Audit(author, "board settings", Ev("au.board_settings", project, c.ShowBacklog)); err != nil {
			return err
		}
		return tx.Audit(author, "board settings", Ev("au.board_groups", project, c.CollapseGroups))
	})
}

// SetChecklists заменяет настройку перечисленных полей проекта; неупомянутые остаются как были.
func SetChecklists(ctx context.Context, r AdminRepo, project string, in map[string]ChecklistCfg, author string) (map[string]ChecklistView, error) {
	if err := r.RequireAdmin(ctx); err != nil {
		return nil, err
	}
	var out map[string]ChecklistView
	err := r.Write(ctx, func(tx AdminTx) error {
		if project == "" {
			return i18n.Invalid("err.checklist.need_project")
		}
		if err := requireProject(tx, project); err != nil {
			return err
		}
		if err := CheckProjectWritable(tx, project); err != nil {
			return err
		}
		fields, err := tx.ChecklistFieldKeys()
		if err != nil {
			return err
		}
		known := map[string]bool{}
		for _, k := range fields {
			known[k] = true
		}
		keys := make([]string, 0, len(in))
		for k := range in {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if !known[k] {
				return i18n.Invalid("err.checklist.unknown_field", k, strings.Join(fields, ", "))
			}
			c := in[k]
			if err := validateChecklist(k, &c); err != nil {
				return err
			}
			if err := tx.PutChecklist(k, project, c); err != nil {
				return err
			}
			if err := tx.Audit(author, "checklist "+k, Ev("au.checklist_settings", project, c.Enabled, c.Mode)); err != nil {
				return err
			}
		}
		out, err = tx.ChecklistViews(project)
		return err
	})
	return out, err
}
