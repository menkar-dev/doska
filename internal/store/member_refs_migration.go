package store

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const danglingMembersSQL = `SELECT m.project, m.subject_kind, m.subject, m.role FROM project_role_members m
	WHERE (m.subject_kind = 'user' AND NOT EXISTS (SELECT 1 FROM users u WHERE CAST(u.id AS TEXT) = m.subject))
		OR (m.subject_kind = 'group' AND NOT EXISTS (SELECT 1 FROM user_groups g WHERE g.key = m.subject))
	ORDER BY m.project, m.subject_kind, m.subject`

func reportDanglingMembers(r pgxRunner, stamp string) error {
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
