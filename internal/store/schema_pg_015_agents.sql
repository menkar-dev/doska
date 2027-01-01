-- Agent pool: role, alias and the name given out. Idempotent.

CREATE TABLE IF NOT EXISTS agent_profiles (
	user_id      bigint PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
	role         text   NOT NULL DEFAULT '' CHECK (char_length(role) <= 32),
	alias_of     bigint REFERENCES users(id) ON DELETE CASCADE CHECK (alias_of <> user_id),
	leased_until timestamptz,
	lease_card   text   NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS agent_profiles_alias ON agent_profiles (alias_of);
