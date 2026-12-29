package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/menkar-dev/doska/internal/issue"
)

// Прежняя project_members остаётся: по ней работают проверки, пока их не переведут на Can.

// Только пока схем нет: повторный накат не возвращает снятых администратором участников.
var seedRoleGrants = map[string][]string{
	issue.RoleKeyViewer:    {issue.PermBrowse},
	issue.RoleKeyDeveloper: {issue.PermBrowse, issue.PermCreate, issue.PermEdit, issue.PermTransition, issue.PermComment},
	// the list of that schema version; assign, take and plan come with the split
	issue.RoleKeyAdministrator: {issue.PermBrowse, issue.PermCreate, issue.PermEdit, issue.PermTransition, issue.PermComment,
		issue.PermDelete, issue.PermManageSprints, issue.PermAdminister},
}

func seedRoles(r pgxRunner) error {
	have, err := r.rows(`SELECT 1 FROM permission_schemes LIMIT 1`)
	if err != nil || len(have) > 0 {
		return err
	}
	if err := r.exec(`INSERT INTO roles(key, name) VALUES (?, 'Administrator'), (?, 'Developer'), (?, 'Viewer') ON CONFLICT DO NOTHING`,
		issue.RoleKeyAdministrator, issue.RoleKeyDeveloper, issue.RoleKeyViewer); err != nil {
		return err
	}
	ids, err := r.rows(`INSERT INTO permission_schemes(name, is_default) VALUES ('Default', ?) RETURNING id`, true)
	if err != nil {
		return err
	}
	id := ids[0][0]
	for _, role := range []string{issue.RoleKeyAdministrator, issue.RoleKeyDeveloper, issue.RoleKeyViewer} {
		for _, p := range seedRoleGrants[role] {
			if err := r.exec(`INSERT INTO scheme_grants(scheme_id, permission, role) VALUES (?, ?, ?)`, id, p, role); err != nil {
				return err
			}
		}
	}
	if err := r.exec(`UPDATE projects SET permission_scheme = ? WHERE permission_scheme IS NULL`, id); err != nil {
		return err
	}
	if err := r.exec(`INSERT INTO project_role_members(project, subject_kind, subject, role)
		SELECT p.key, 'user', CAST(u.id AS TEXT), ? FROM projects p, users u WHERE u.kind = 'owner' ON CONFLICT DO NOTHING`,
		issue.RoleKeyAdministrator); err != nil {
		return err
	}
	if err := r.exec(`INSERT INTO project_role_members(project, subject_kind, subject, role)
		SELECT m.project, 'user', CAST(m.user_id AS TEXT), CASE m.role WHEN 'editor' THEN ? ELSE ? END
		FROM project_members m WHERE true ON CONFLICT DO NOTHING`, issue.RoleKeyDeveloper, issue.RoleKeyViewer); err != nil {
		return err
	}
	// Агенты пишут общим токеном во все проекты.
	if err := r.exec(`INSERT INTO project_role_members(project, subject_kind, subject, role)
		SELECT p.key, 'user', CAST(u.id AS TEXT), ? FROM projects p, users u WHERE u.kind = 'agent' ON CONFLICT DO NOTHING`,
		issue.RoleKeyDeveloper); err != nil {
		return err
	}
	return nil
}

func seedRolesPG(ctx context.Context, tx pgx.Tx) error {
	return seedRoles(pgxRunner{ctx, tx})
}
