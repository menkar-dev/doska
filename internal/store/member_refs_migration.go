package store

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Участники проекта со ссылками (SQLite №37, Postgres шаг member-refs): вместо subject_kind + subject —
// user_id и group_key с внешними ключами.

const memberRefsSQLite = `
	CREATE TABLE project_role_members_new (
		project   TEXT NOT NULL REFERENCES projects(key) ON DELETE CASCADE,
		user_id   INTEGER REFERENCES users(id) ON DELETE CASCADE,
		group_key TEXT REFERENCES user_groups(key) ON DELETE CASCADE,
		role      TEXT NOT NULL REFERENCES roles(key),
		CHECK ((user_id IS NULL) <> (group_key IS NULL))
	);
	INSERT INTO project_role_members_new(project, user_id, group_key, role)
		SELECT m.project, u.id, NULL, m.role FROM project_role_members m
		JOIN users u ON m.subject_kind = 'user' AND CAST(u.id AS TEXT) = m.subject;
	INSERT INTO project_role_members_new(project, user_id, group_key, role)
		SELECT m.project, NULL, g.key, m.role FROM project_role_members m
		JOIN user_groups g ON m.subject_kind = 'group' AND g.key = m.subject;
	DROP TABLE project_role_members;
	ALTER TABLE project_role_members_new RENAME TO project_role_members;` + memberRefsIndexes

const memberRefsIndexes = `
	CREATE UNIQUE INDEX project_role_members_user ON project_role_members(project, user_id) WHERE user_id IS NOT NULL;
	CREATE UNIQUE INDEX project_role_members_group ON project_role_members(project, group_key) WHERE group_key IS NOT NULL;
	CREATE INDEX project_role_members_user_id ON project_role_members(user_id);
	CREATE INDEX project_role_members_group_key ON project_role_members(group_key);
	CREATE INDEX IF NOT EXISTS project_role_members_role ON project_role_members(role);`

const danglingMembersSQL = `SELECT m.project, m.subject_kind, m.subject, m.role FROM project_role_members m
	WHERE (m.subject_kind = 'user' AND NOT EXISTS (SELECT 1 FROM users u WHERE CAST(u.id AS TEXT) = m.subject))
		OR (m.subject_kind = 'group' AND NOT EXISTS (SELECT 1 FROM user_groups g WHERE g.key = m.subject))
	ORDER BY m.project, m.subject_kind, m.subject`

// reportDanglingMembers записывает строки, которые перенос отбросит: в лог миграции и в журнал настроек.
func reportDanglingMembers(r migRunner, stamp string) error {
	rows, err := r.rows(danglingMembersSQL)
	if err != nil || len(rows) == 0 {
		return err
	}
	list := make([]string, len(rows))
	for i, x := range rows {
		list[i] = fmt.Sprintf("%s: %s %q, роль %s", migStr(x[0]), migStr(x[1]), migStr(x[2]), migStr(x[3]))
	}
	text := fmt.Sprintf("Участники проектов, не указывающие ни на пользователя, ни на группу, не перенесены (%d): %s",
		len(rows), strings.Join(list, "; "))
	log.Printf("миграция участников проектов: %s", text)
	return r.exec(`INSERT INTO audit(at, author, subject, text) VALUES (?, 'миграция', 'project_role_members', ?)`, stamp, text)
}

// migrateMemberRefsSQLite — №37. Повторный накат (откат user_version) видит новую таблицу и ничего не делает.
func migrateMemberRefsSQLite(ctx context.Context, tx *sql.Tx) error {
	var old int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('project_role_members') WHERE name = 'subject_kind'`).Scan(&old); err != nil || old == 0 {
		return err
	}
	if err := reportDanglingMembers(sqlRunner{ctx, tx}, time.Now().UTC().Format(TimeLayout)); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, memberRefsSQLite)
	return err
}

func migrateMemberRefsPG(ctx context.Context, tx pgx.Tx) error {
	r := pgxRunner{ctx, tx}
	old, err := r.rows(`SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema()
		AND table_name = 'project_role_members' AND column_name = 'subject_kind'`)
	if err != nil || len(old) == 0 {
		return err
	}
	if err := reportDanglingMembers(r, time.Now().UTC().Format(TimeLayout)); err != nil {
		return err
	}
	ddl, err := pgSchemaFS.ReadFile("schema_pg_013_member_refs.sql")
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, string(ddl))
	return err
}
