-- Миграция №18 схемы Postgres (SQLite №38): привязки личностей (provider, subject) → пользователь; существующие
-- люди и владелец получают привязку встроенного входа. Идемпотентна.

CREATE TABLE IF NOT EXISTS user_identities (
	provider   text        NOT NULL CHECK (char_length(provider) BETWEEN 1 AND 32),
	subject    text        NOT NULL CHECK (char_length(subject) BETWEEN 1 AND 255),
	user_id    bigint      NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	created_at timestamptz NOT NULL,
	PRIMARY KEY (provider, subject)
);
CREATE INDEX IF NOT EXISTS user_identities_user ON user_identities (user_id);
INSERT INTO user_identities(provider, subject, user_id, created_at)
	SELECT 'builtin', username, id, created_at FROM users WHERE kind <> 'agent' ON CONFLICT DO NOTHING;
