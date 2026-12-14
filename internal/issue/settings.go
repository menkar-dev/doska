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
	ProjectExists(ctx context.Context, key string) (bool, error)
	// ChecklistFieldKeys — ключи полей-чеклистов по возрастанию.
	ChecklistFieldKeys(ctx context.Context) ([]string, error)
	// ChecklistViews — настройка обоих списков проекта.
	ChecklistViews(ctx context.Context, project string) (map[string]ChecklistView, error)
	// BoardCfg — текущая настройка доски проекта (умолчания, если записи нет).
	BoardCfg(ctx context.Context, project string) (BoardCfg, error)
}

// SettingsWrites — записи сценариев настроек проекта.
type SettingsWrites interface {
	PutBoardSettings(ctx context.Context, project string, c BoardCfg) error
	// PutChecklist пишет настройку списка field в проекте; остальные поля проекта остаются как были.
	PutChecklist(ctx context.Context, field, project string, c ChecklistCfg) error
}

func requireProject(ctx context.Context, q SettingsReads, key string) error {
	ok, err := q.ProjectExists(ctx, key)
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

// SetBoardSettings меняет присланные поля настройки доски проекта, остальные остаются как были.
// Чтение и запись — в одной транзакции: параллельные частичные PUT не затирают друг друга.
// Аудит — по каждому реально изменившемуся полю; нет присланных полей — отказ.
func SetBoardSettings(ctx context.Context, r AdminRepo, project string, show, collapse *bool, author string) (BoardCfg, error) {
	if err := r.RequireAdmin(ctx); err != nil {
		return BoardCfg{}, err
	}
	if show == nil && collapse == nil {
		return BoardCfg{}, i18n.Invalid("err.settings.show_backlog")
	}
	var out BoardCfg
	err := r.Write(ctx, func(tx AdminTx) error {
		if err := requireProject(ctx, tx, project); err != nil {
			return err
		}
		if err := CheckProjectWritable(ctx, tx, project); err != nil {
			return err
		}
		cur, err := tx.BoardCfg(ctx, project)
		if err != nil {
			return err
		}
		out = cur
		if show != nil {
			out.ShowBacklog = *show
		}
		if collapse != nil {
			out.CollapseGroups = *collapse
		}
		if err := tx.PutBoardSettings(ctx, project, out); err != nil {
			return err
		}
		if out.ShowBacklog != cur.ShowBacklog || (show != nil && collapse == nil) {
			if err := tx.Audit(ctx, author, "board settings", Ev("au.board_settings", project, out.ShowBacklog)); err != nil {
				return err
			}
		}
		if out.CollapseGroups != cur.CollapseGroups {
			return tx.Audit(ctx, author, "board settings", Ev("au.board_groups", project, out.CollapseGroups))
		}
		return nil
	})
	return out, err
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
		if err := requireProject(ctx, tx, project); err != nil {
			return err
		}
		if err := CheckProjectWritable(ctx, tx, project); err != nil {
			return err
		}
		fields, err := tx.ChecklistFieldKeys(ctx)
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
			if err := tx.PutChecklist(ctx, k, project, c); err != nil {
				return err
			}
			if err := tx.Audit(ctx, author, "checklist "+k, Ev("au.checklist_settings", project, c.Enabled, c.Mode)); err != nil {
				return err
			}
		}
		out, err = tx.ChecklistViews(ctx, project)
		return err
	})
	return out, err
}
