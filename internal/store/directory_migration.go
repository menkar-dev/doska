package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/menkar-dev/doska/internal/issue"
)

// Справочник пользователей (SQLite №34, Postgres schema_pg_010 + шаг directory-agents). Подпись владельца в
// данных — литерал первого посева, дальше её читают только из строки kind = owner.
// directorySQL — №34 без столбцов users: повторный накат (откат user_version в тестах) ничего не меняет.
const directorySQL = `
	UPDATE users SET author = username WHERE author = '';
	UPDATE users SET kind = 'owner', author = 'владелец' WHERE username = 'owner' AND kind <> 'owner';
	CREATE UNIQUE INDEX IF NOT EXISTS users_author ON users(author);
	CREATE UNIQUE INDEX IF NOT EXISTS users_one_owner ON users(kind) WHERE kind = 'owner';
	CREATE TABLE IF NOT EXISTS api_tokens (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		name         TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 64),
		prefix       TEXT NOT NULL UNIQUE,
		hash         TEXT NOT NULL,
		created_at   TEXT NOT NULL,
		last_used_at TEXT,
		expires_at   TEXT,
		revoked_at   TEXT
	);
	CREATE INDEX IF NOT EXISTS api_tokens_user ON api_tokens(user_id);
	CREATE TABLE IF NOT EXISTS legacy_token_usage (
		author     TEXT PRIMARY KEY,
		requests   INTEGER NOT NULL DEFAULT 0,
		first_at TEXT NOT NULL,
		last_at  TEXT NOT NULL
	);`

// agentNamesSQL — все имена, под которыми кто-то пишет или кому назначено, кроме уже записанных в справочник.
const agentNamesSQL = `SELECT n FROM (
		SELECT assignee AS n FROM tasks UNION SELECT author FROM entries UNION SELECT author FROM worklogs
		UNION SELECT author FROM attachments UNION SELECT author FROM saved_filters UNION SELECT who FROM watchers
		UNION SELECT who FROM notifications) x
	WHERE n <> '' AND n NOT IN (SELECT author FROM users) ORDER BY n`

// AgentUsername — служебный логин строки агента: «~» не проходит проверку имени человека, войти им нельзя,
// и человек не займёт его при создании.
func AgentUsername(author string) string {
	h := sha256.Sum256([]byte(author))
	return "~" + hex.EncodeToString(h[:8])
}

// ownerAlias — имя сводится к владельцу (owner, me, подпись владельца): строкой агента оно не станет.
func ownerAlias(name, owner string) bool {
	return strings.EqualFold(name, issue.OwnerUser) || strings.EqualFold(name, "me") || strings.EqualFold(name, owner)
}

// seedAgents заводит строку kind = agent на каждое имя из данных, которого нет в справочнике.
func seedAgents(r migRunner, stamp string) error {
	owner := issue.DefaultOwnerAuthor
	rows, err := r.rows(`SELECT author FROM users WHERE kind = 'owner'`)
	if err != nil {
		return err
	}
	if len(rows) == 1 {
		owner = migStr(rows[0][0])
	}
	names, err := r.rows(agentNamesSQL)
	if err != nil {
		return err
	}
	for _, row := range names {
		n := migStr(row[0])
		if ownerAlias(n, owner) {
			continue
		}
		if err := r.exec(`INSERT INTO users(username, name, role, kind, author, created_at) VALUES (?, ?, 'member', 'agent', ?, ?)
			ON CONFLICT DO NOTHING`, AgentUsername(n), n, n, stamp); err != nil {
			return err
		}
	}
	return nil
}

// migrateDirectorySQLite — №34: столбцы справочника, если их ещё нет, таблицы токенов и посев агентов.
func migrateDirectorySQLite(ctx context.Context, tx *sql.Tx) error {
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('users') WHERE name = 'kind'`).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE users ADD COLUMN kind TEXT NOT NULL DEFAULT 'human' CHECK (kind IN ('owner', 'human', 'agent'));
			ALTER TABLE users ADD COLUMN author TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, directorySQL); err != nil {
		return err
	}
	return seedAgents(sqlRunner{ctx, tx}, time.Now().UTC().Format(TimeLayout))
}

func seedAgentsPG(ctx context.Context, tx pgx.Tx) error {
	return seedAgents(pgxRunner{ctx, tx}, time.Now().UTC().Format(TimeLayout))
}
