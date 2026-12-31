package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/menkar-dev/doska/internal/issue"
)

func readTypes(ctx context.Context, q Querier) (issue.Types, error) {
	rows, err := q.QueryContext(ctx, `SELECT key, name, icon, color, level, aliases FROM issue_types ORDER BY pos, key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := issue.Types{}
	for rows.Next() {
		var t issue.TaskType
		var aliases string
		if err := rows.Scan(&t.Key, &t.Label, &t.Icon, &t.Color, &t.Level, &aliases); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(aliases), &t.Aliases); err != nil {
			return nil, fmt.Errorf("issue_types.aliases of %s: %w", t.Key, err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func readProjectTypes(ctx context.Context, q Querier, project string) (issue.ProjectTypes, error) {
	var out issue.ProjectTypes
	rows, err := q.QueryContext(ctx, `SELECT s.type, s.is_default FROM project_issue_types s JOIN issue_types t ON t.key = s.type
		WHERE s.project = ? ORDER BY t.pos, t.key`, project)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var def bool
		if err := rows.Scan(&key, &def); err != nil {
			return out, err
		}
		out.Types = append(out.Types, key)
		if def {
			out.Default = key
		}
	}
	return out, rows.Err()
}

// ProjectTypeSets are the narrowed sets by project.
func (s *Store) ProjectTypeSets(ctx context.Context) (map[string]issue.ProjectTypes, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT project, type, is_default FROM project_issue_types`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]issue.ProjectTypes{}
	for rows.Next() {
		var project, key string
		var def bool
		if err := rows.Scan(&project, &key, &def); err != nil {
			return nil, err
		}
		set := out[project]
		set.Types = append(set.Types, key)
		if def {
			set.Default = key
		}
		out[project] = set
	}
	return out, rows.Err()
}

// ReadTypes is the dictionary over a connection of the caller.
func ReadTypes(ctx context.Context, q Querier) (issue.Types, error) { return readTypes(ctx, q) }

// Types reads the dictionary; the caller reads it once for a page or an operation.
func (s *Store) Types(ctx context.Context) (issue.Types, error) { return readTypes(ctx, s.DB) }

func (s *Store) ProjectTypes(ctx context.Context, project string) (issue.ProjectTypes, error) {
	return readProjectTypes(ctx, s.DB, project)
}

type typeRepo struct{ q Querier }

func (r typeRepo) Types(ctx context.Context) (issue.Types, error) { return readTypes(ctx, r.q) }

func (r typeRepo) ProjectTypes(ctx context.Context, project string) (issue.ProjectTypes, error) {
	return readProjectTypes(ctx, r.q, project)
}

type typeTx struct {
	typeRepo
	tx *sql.Tx
}

func aliasesText(a []string) string {
	b, _ := json.Marshal(append([]string{}, a...))
	return string(b)
}

func (t typeTx) InsertType(ctx context.Context, v issue.TaskType, pos int) error {
	if pos < 0 {
		if err := t.q.QueryRowContext(ctx, `SELECT COALESCE(MAX(pos) + 1, 0) FROM issue_types`).Scan(&pos); err != nil {
			return err
		}
	}
	_, err := t.tx.ExecContext(ctx, `INSERT INTO issue_types(key, name, icon, color, level, pos, aliases) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		v.Key, v.Label, v.Icon, v.Color, v.Level, pos, aliasesText(v.Aliases))
	return err
}

func (t typeTx) SaveType(ctx context.Context, v issue.TaskType, pos int) error {
	_, err := t.tx.ExecContext(ctx, `UPDATE issue_types SET name = ?, icon = ?, color = ?, level = ?, aliases = ?,
		pos = CASE WHEN CAST(? AS integer) < 0 THEN pos ELSE CAST(? AS integer) END WHERE key = ?`,
		v.Label, v.Icon, v.Color, v.Level, aliasesText(v.Aliases), pos, pos, v.Key)
	return err
}

func (t typeTx) DeleteType(ctx context.Context, key string) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM field_config WHERE issue_type = ?`, key); err != nil {
		return err
	}
	_, err := t.tx.ExecContext(ctx, `DELETE FROM issue_types WHERE key = ?`, key)
	return err
}

func (t typeTx) TypeUse(ctx context.Context, key string) (issues, projects int, err error) {
	err = t.q.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM tasks WHERE type = ?),
		(SELECT COUNT(*) FROM project_issue_types WHERE type = ?)`, key, key).Scan(&issues, &projects)
	return issues, projects, err
}

func (t typeTx) SetProjectTypes(ctx context.Context, project string, set issue.ProjectTypes) error {
	if _, err := t.tx.ExecContext(ctx, `DELETE FROM project_issue_types WHERE project = ?`, project); err != nil {
		return err
	}
	for _, key := range set.Types {
		if _, err := t.tx.ExecContext(ctx, `INSERT INTO project_issue_types(project, type, is_default) VALUES (?, ?, ?)`,
			project, key, key == set.Default); err != nil {
			return err
		}
	}
	return nil
}

// parentType is the type of the parent, "" without one.
func parentType(ctx context.Context, q Querier, parent int64) (string, error) {
	if parent == 0 {
		return "", nil
	}
	var pt string
	err := q.QueryRowContext(ctx, `SELECT type FROM tasks WHERE id = ?`, parent).Scan(&pt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", taskNotFound(parent)
	}
	return pt, err
}
