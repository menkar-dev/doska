package main

// Настройка проекта «показывать панель Backlog на доске» лежит в fields.config строкой типа
// settings: {"projects": {"<KEY>": {"show_backlog": false}}}. Нет записи — включено.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

const fieldBoardSettings = "ui_board"

type boardCfg struct {
	ShowBacklog bool `json:"show_backlog"`
}

func loadBoardSettings(q querier) (map[string]bool, error) {
	var cfg string
	err := q.QueryRow(`SELECT config FROM fields WHERE key = ?`, fieldBoardSettings).Scan(&cfg)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, err
	}
	var c struct {
		Projects map[string]struct {
			ShowBacklog *bool `json:"show_backlog"`
		} `json:"projects"`
	}
	if err := json.Unmarshal([]byte(cfg), &c); err != nil {
		return nil, fmt.Errorf("fields.config of %s: %w", fieldBoardSettings, err)
	}
	out := map[string]bool{}
	for k, v := range c.Projects {
		if v.ShowBacklog != nil {
			out[k] = *v.ShowBacklog
		}
	}
	return out, nil
}

// BoardBacklogShown — показывать ли панель на доске: проект один — по его настройке, иначе если
// включена хотя бы у одного из видимых.
func (s *Store) BoardBacklogShown(ctx context.Context, project string, visible []*Project) bool {
	set, err := loadBoardSettings(s.db)
	if err != nil {
		return true
	}
	on := func(key string) bool {
		v, ok := set[key]
		return !ok || v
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
func (s *Store) BoardSettings(ctx context.Context, project string) (boardCfg, error) {
	if project != "" && !canSee(ctx, project) {
		return boardCfg{}, hiddenProject(project)
	}
	if err := projectExists(s.db, project); err != nil {
		return boardCfg{}, err
	}
	set, err := loadBoardSettings(s.db)
	if err != nil {
		return boardCfg{}, err
	}
	v, ok := set[project]
	return boardCfg{ShowBacklog: !ok || v}, nil
}

func (s *Store) SetBoardSettings(ctx context.Context, project string, c boardCfg, author string) (boardCfg, error) {
	if err := requireAdmin(ctx); err != nil {
		return boardCfg{}, err
	}
	err := s.write(ctx, func(tx *sql.Tx) error {
		if err := projectExists(tx, project); err != nil {
			return err
		}
		if err := projectWritable(tx, project); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO fields(key, name, type, config) VALUES ('` + fieldBoardSettings + `', 'Board', 'settings', '{"projects":{}}') ON CONFLICT (key) DO NOTHING`); err != nil {
			return err
		}
		var raw string
		if err := tx.QueryRow(`SELECT config FROM fields WHERE key = ?`, fieldBoardSettings).Scan(&raw); err != nil {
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
		b, _ := json.Marshal(c)
		projects[project] = b
		m["projects"], _ = json.Marshal(projects)
		out, err := json.Marshal(m)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE fields SET config = ? WHERE key = ?`, string(out), fieldBoardSettings); err != nil {
			return err
		}
		return s.audit(tx, author, "board settings", fmt.Sprintf("project %s: show_backlog=%v", project, c.ShowBacklog))
	})
	return c, err
}

// dropBoardSettings убирает настройку удалённого проекта: новый проект с тем же ключом стартует с панелью.
func dropBoardSettings(tx *sql.Tx, project string) error {
	var raw string
	err := tx.QueryRow(`SELECT config FROM fields WHERE key = ?`, fieldBoardSettings).Scan(&raw)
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
	_, err = tx.Exec(`UPDATE fields SET config = ? WHERE key = ?`, string(out), fieldBoardSettings)
	return err
}
