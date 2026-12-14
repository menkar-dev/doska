package store

// Настройка проекта «показывать панель Backlog на доске» лежит в fields.config строкой типа
// settings: {"projects": {"<KEY>": {"show_backlog": false}}}. Нет записи — включено.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/menkar-dev/doska/internal/issue"
)

const fieldBoardSettings = "ui_board"

// BoardCfg — настройка доски одного проекта; сценарий записи — в internal/issue.
type BoardCfg = issue.BoardCfg

// boardRec — запись проекта; nil — не задано, действует умолчание.
type boardRec struct {
	ShowBacklog    *bool `json:"show_backlog"`
	CollapseGroups *bool `json:"collapse_groups"`
}

func loadBoardSettings(ctx context.Context, q Querier) (map[string]boardRec, error) {
	var cfg string
	err := q.QueryRowContext(ctx, `SELECT config FROM fields WHERE key = ?`, fieldBoardSettings).Scan(&cfg)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]boardRec{}, nil
	}
	if err != nil {
		return nil, err
	}
	var c struct {
		Projects map[string]boardRec `json:"projects"`
	}
	if err := json.Unmarshal([]byte(cfg), &c); err != nil {
		return nil, fmt.Errorf("fields.config of %s: %w", fieldBoardSettings, err)
	}
	if c.Projects == nil {
		c.Projects = map[string]boardRec{}
	}
	return c.Projects, nil
}

// BoardBacklogShown — показывать ли панель на доске: проект один — по его настройке, иначе если
// включена хотя бы у одного из видимых.
func (s *Store) BoardBacklogShown(ctx context.Context, project string, visible []*Project) bool {
	set, err := loadBoardSettings(ctx, s.DB)
	if err != nil {
		return true
	}
	on := func(key string) bool {
		v := set[key].ShowBacklog
		return v == nil || *v
	}
	if project != "" {
		return on(project)
	}
	for _, p := range visible {
		if on(p.Key) {
			return true
		}
	}
	return len(visible) == 0
}

// BoardSettings — настройка доски одного проекта.
func (s *Store) BoardSettings(ctx context.Context, project string) (BoardCfg, error) {
	if project != "" && !canSee(ctx, project) {
		return BoardCfg{}, hiddenProject(project)
	}
	if err := projectExists(ctx, s.DB, project); err != nil {
		return BoardCfg{}, err
	}
	set, err := loadBoardSettings(ctx, s.DB)
	if err != nil {
		return BoardCfg{}, err
	}
	return set[project].cfg(), nil
}

func (r boardRec) cfg() BoardCfg {
	return BoardCfg{ShowBacklog: r.ShowBacklog == nil || *r.ShowBacklog, CollapseGroups: r.CollapseGroups != nil && *r.CollapseGroups}
}

// GroupsCollapsed — свёрнуты ли группы списков по умолчанию: проект один — по его настройке,
// иначе только если свёрнуты у всех видимых.
func (s *Store) GroupsCollapsed(ctx context.Context, project string, visible []*Project) bool {
	set, err := loadBoardSettings(ctx, s.DB)
	if err != nil {
		return false
	}
	on := func(key string) bool { v := set[key].CollapseGroups; return v != nil && *v }
	if project != "" {
		return on(project)
	}
	for _, p := range visible {
		if !on(p.Key) {
			return false
		}
	}
	return len(visible) > 0
}

// dropBoardSettings убирает настройку удалённого проекта: новый проект с тем же ключом стартует с панелью.
func dropBoardSettings(ctx context.Context, tx *sql.Tx, project string) error {
	var raw string
	err := tx.QueryRowContext(ctx, `SELECT config FROM fields WHERE key = ?`, fieldBoardSettings).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return err
	}
	projects := map[string]json.RawMessage{}
	if p, ok := m["projects"]; ok {
		if err := json.Unmarshal(p, &projects); err != nil {
			return err
		}
	}
	if _, ok := projects[project]; !ok {
		return nil
	}
	delete(projects, project)
	m["projects"], _ = json.Marshal(projects)
	out, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE fields SET config = ? WHERE key = ?`, string(out), fieldBoardSettings)
	return err
}
