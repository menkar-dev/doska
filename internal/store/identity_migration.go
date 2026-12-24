package store

// identitiesSQL — №38: привязки личностей; существующие люди и владелец получают привязку встроенного входа.
const identitiesSQL = `
	CREATE TABLE IF NOT EXISTS user_identities (
		provider   TEXT NOT NULL CHECK (length(provider) BETWEEN 1 AND 32),
		subject    TEXT NOT NULL CHECK (length(subject) BETWEEN 1 AND 255),
		user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		created_at TEXT NOT NULL,
		PRIMARY KEY (provider, subject)
	);
	CREATE INDEX IF NOT EXISTS user_identities_user ON user_identities(user_id);
	INSERT INTO user_identities(provider, subject, user_id, created_at)
		SELECT 'builtin', username, id, created_at FROM users WHERE kind <> 'agent' ON CONFLICT DO NOTHING;`
