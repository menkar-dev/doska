package store

// Пул агентов (SQLite №39, Postgres schema_pg_015): роль, псевдоним и выдача имени.
const agentProfilesSQL = `
	CREATE TABLE IF NOT EXISTS agent_profiles (
		user_id      INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
		role         TEXT NOT NULL DEFAULT '' CHECK (length(role) <= 32),
		alias_of     INTEGER REFERENCES users(id) ON DELETE CASCADE CHECK (alias_of <> user_id),
		leased_until TEXT,
		lease_card   TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX IF NOT EXISTS agent_profiles_alias ON agent_profiles(alias_of);`
