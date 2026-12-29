-- The account that created the issue. Set on creation; a merge of agents moves it.
ALTER TABLE tasks ADD COLUMN author_id bigint REFERENCES users(id) ON DELETE SET NULL;
CREATE INDEX tasks_author_id ON tasks (author_id);
ALTER TABLE project_role_members ADD CONSTRAINT project_role_members_not_author CHECK (role <> '@author');
UPDATE tasks SET author_id = (
	SELECT COALESCE(p.alias_of, u.id)
	FROM (SELECT author FROM entries WHERE task_id = tasks.id ORDER BY id LIMIT 1) f
	JOIN users u ON u.author = f.author
	LEFT JOIN agent_profiles p ON p.user_id = u.id);
