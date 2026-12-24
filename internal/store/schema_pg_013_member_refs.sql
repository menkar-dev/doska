-- Миграция №17 схемы Postgres (SQLite №37): участники проекта ссылаются на пользователя или группу внешним
-- ключом. Выполняется шагом member-refs: он же пропускает уже переведённую таблицу и записывает отброшенное.

ALTER TABLE project_role_members
	ADD COLUMN user_id   bigint REFERENCES users(id) ON DELETE CASCADE,
	ADD COLUMN group_key text   REFERENCES user_groups(key) ON DELETE CASCADE;
UPDATE project_role_members m SET user_id = u.id FROM users u WHERE m.subject_kind = 'user' AND u.id::text = m.subject;
UPDATE project_role_members m SET group_key = g.key FROM user_groups g WHERE m.subject_kind = 'group' AND g.key = m.subject;
DELETE FROM project_role_members WHERE user_id IS NULL AND group_key IS NULL;
ALTER TABLE project_role_members
	DROP CONSTRAINT project_role_members_pkey,
	DROP COLUMN subject_kind,
	DROP COLUMN subject,
	ADD CONSTRAINT project_role_members_one_subject CHECK ((user_id IS NULL) <> (group_key IS NULL));
CREATE UNIQUE INDEX project_role_members_user ON project_role_members (project, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX project_role_members_group ON project_role_members (project, group_key) WHERE group_key IS NOT NULL;
CREATE INDEX project_role_members_user_id ON project_role_members (user_id);
CREATE INDEX project_role_members_group_key ON project_role_members (group_key);
CREATE INDEX IF NOT EXISTS project_role_members_role ON project_role_members (role);
