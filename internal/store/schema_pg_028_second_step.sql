-- The second step at sign-in. secret is sealed with the server key; recovery codes are kept as hashes only.
CREATE TABLE IF NOT EXISTS second_steps (
	user_id    bigint      PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
	secret     text        NOT NULL,
	enabled_at timestamptz,
	last_step  bigint      NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS recovery_codes (
	user_id bigint      NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	hash    text        NOT NULL,
	used_at timestamptz,
	PRIMARY KEY (user_id, hash)
);
