package store

import (
	"context"
	"database/sql"

	"github.com/jackc/pgx/v5"

	"github.com/menkar-dev/doska/internal/issue"
)

// Роли, группы и схемы прав (SQLite №35, Postgres schema_pg_011 + шаг project-roles). Прежняя project_members
// (editor|viewer) остаётся как есть: по ней работают нынешние проверки, пока их не переведут на Can.

// rolesSQL — №35 без столбца projects.permission_scheme: повторный накат ничего не меняет.
const rolesSQL = `
	CREATE TABLE IF NOT EXISTS roles (
		key  TEXT PRIMARY KEY CHECK (length(key) BETWEEN 2 AND 32),
		name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 64)
	);
	CREATE TABLE IF NOT EXISTS user_groups (
		key  TEXT PRIMARY KEY CHECK (length(key) BETWEEN 2 AND 32),
		name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 64)
	);
	CREATE TABLE IF NOT EXISTS group_members (
		group_key TEXT NOT NULL REFERENCES user_groups(key) ON DELETE CASCADE,
		user_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		PRIMARY KEY (group_key, user_id)
	);
	CREATE INDEX IF NOT EXISTS group_members_user ON group_members(user_id);
	CREATE TABLE IF NOT EXISTS permission_schemes (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		name       TEXT NOT NULL UNIQUE CHECK (length(name) BETWEEN 1 AND 64),
		is_default INTEGER NOT NULL DEFAULT 0 CHECK (is_default IN (0, 1))
	);
	CREATE UNIQUE INDEX IF NOT EXISTS permission_schemes_one_default ON permission_schemes(is_default) WHERE is_default = 1;
	CREATE TABLE IF NOT EXISTS scheme_grants (
		scheme_id  INTEGER NOT NULL REFERENCES permission_schemes(id) ON DELETE CASCADE,
		permission TEXT NOT NULL CHECK (permission IN ('browse', 'create', 'edit', 'transition', 'comment', 'delete', 'manage_sprints', 'administer')),
		role       TEXT NOT NULL REFERENCES roles(key),
		PRIMARY KEY (scheme_id, permission, role)
	);
	CREATE INDEX IF NOT EXISTS scheme_grants_role ON scheme_grants(role);
	CREATE TABLE IF NOT EXISTS project_role_members (
		project      TEXT NOT NULL REFERENCES projects(key) ON DELETE CASCADE,
		subject_kind TEXT NOT NULL CHECK (subject_kind IN ('user', 'group')),
		subject      TEXT NOT NULL,
		role         TEXT NOT NULL REFERENCES roles(key),
		PRIMARY KEY (project, subject_kind, subject)
	);
	CREATE INDEX IF NOT EXISTS project_role_members_role ON project_role_members(role);`

// seedRoleGrants — посев ролей и схемы по умолчанию и перенос сегодняшних прав. Только пока схем нет:
// повторный накат не возвращает снятых администратором участников.
var seedRoleGrants = map[string][]string{
	issue.RoleKeyViewer:        {issue.PermBrowse},
	issue.RoleKeyDeveloper:     {issue.PermBrowse, issue.PermCreate, issue.PermEdit, issue.PermTransition, issue.PermComment},
	issue.RoleKeyAdministrator: issue.Permissions,
}

func seedRoles(r migRunner) error {
	have, err := r.rows(`SELECT 1 FROM permission_schemes LIMIT 1`)
	if err != nil || len(have) > 0 {
		return err
	}
	if err := r.exec(`INSERT INTO roles(key, name) VALUES (?, 'Administrator'), (?, 'Developer'), (?, 'Viewer') ON CONFLICT DO NOTHING`,
		issue.RoleKeyAdministrator, issue.RoleKeyDeveloper, issue.RoleKeyViewer); err != nil {
		return err
	}
	ids, err := r.rows(`INSERT INTO permission_schemes(name, is_default) VALUES ('Default', ?) RETURNING id`, true)
	if err != nil {
		return err
	}
	id := ids[0][0]
	for _, role := range []string{issue.RoleKeyAdministrator, issue.RoleKeyDeveloper, issue.RoleKeyViewer} {
		for _, p := range seedRoleGrants[role] {
			if err := r.exec(`INSERT INTO scheme_grants(scheme_id, permission, role) VALUES (?, ?, ?)`, id, p, role); err != nil {
				return err
			}
		}
	}
	if err := r.exec(`UPDATE projects SET permission_scheme = ? WHERE permission_scheme IS NULL`, id); err != nil {
		return err
	}
	// Владелец — администратор везде.
	if err := r.exec(`INSERT INTO project_role_members(project, subject_kind, subject, role)
		SELECT p.key, 'user', CAST(u.id AS TEXT), ? FROM projects p, users u WHERE u.kind = 'owner' ON CONFLICT DO NOTHING`,
		issue.RoleKeyAdministrator); err != nil {
		return err
	}
	// Люди — как в прежней таблице участников: редактор — разработчик, читатель — читатель.
	if err := r.exec(`INSERT INTO project_role_members(project, subject_kind, subject, role)
		SELECT m.project, 'user', CAST(m.user_id AS TEXT), CASE m.role WHEN 'editor' THEN ? ELSE ? END
		FROM project_members m WHERE true ON CONFLICT DO NOTHING`, issue.RoleKeyDeveloper, issue.RoleKeyViewer); err != nil {
		return err
	}
	// Агенты пишут общим токеном во все проекты — разработчики везде.
	if err := r.exec(`INSERT INTO project_role_members(project, subject_kind, subject, role)
		SELECT p.key, 'user', CAST(u.id AS TEXT), ? FROM projects p, users u WHERE u.kind = 'agent' ON CONFLICT DO NOTHING`,
		issue.RoleKeyDeveloper); err != nil {
		return err
	}
	return nil
}

// migrateRolesSQLite — №35: таблицы прав, столбец схемы у проекта и посев.
func migrateRolesSQLite(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, rolesSQL); err != nil {
		return err
	}
	// Защита повторного наката: после №37 столбцов subject нет.
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('project_role_members') WHERE name = 'subject_kind'`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		if _, err := tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS project_role_members_subject ON project_role_members(subject_kind, subject)`); err != nil {
			return err
		}
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('projects') WHERE name = 'permission_scheme'`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE projects ADD COLUMN permission_scheme INTEGER REFERENCES permission_schemes(id)`); err != nil {
			return err
		}
	}
	return seedRoles(sqlRunner{ctx, tx})
}

func seedRolesPG(ctx context.Context, tx pgx.Tx) error {
	return seedRoles(pgxRunner{ctx, tx})
}
