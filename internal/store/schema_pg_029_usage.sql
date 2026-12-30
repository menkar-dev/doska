-- Usage statistics: counters by day, nothing about who did what or in what order.
CREATE TABLE IF NOT EXISTS usage_counters (
	day      date   NOT NULL,
	name     text   NOT NULL,
	audience text   NOT NULL CHECK (audience IN ('people', 'agents')),
	n        bigint NOT NULL,
	PRIMARY KEY (day, name, audience)
);
