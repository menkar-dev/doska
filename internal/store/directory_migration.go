package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/menkar-dev/doska/internal/issue"
)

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

func ownerAlias(name, owner string) bool {
	return strings.EqualFold(name, issue.OwnerUser) || strings.EqualFold(name, "me") || strings.EqualFold(name, owner) ||
		strings.EqualFold(name, issue.LegacyOwnerAuthor)
}

func seedAgents(r pgxRunner, stamp string) error {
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

func seedAgentsPG(ctx context.Context, tx pgx.Tx) error {
	return seedAgents(pgxRunner{ctx, tx}, time.Now().UTC().Format(TimeLayout))
}
