package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/sqlq"
)

type permissionRepo struct{ q Querier }

type permissionTx struct {
	permissionRepo
	tx *sql.Tx
}

var (
	_ issue.PermissionRepo = permissionRepo{}
	_ issue.PermissionTx   = permissionTx{}
)

func (s *Store) PermissionRepo() issue.PermissionRepo { return permissionRepo{s.DB} }

func (r permissionRepo) Roles(ctx context.Context) ([]*issue.Role, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT key, name FROM roles WHERE key NOT IN (?, ?) ORDER BY key`, issue.RoleKeyAssignee, issue.RoleKeyAuthor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*issue.Role
	for rows.Next() {
		x := &issue.Role{}
		if err := rows.Scan(&x.Key, &x.Name); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (r permissionRepo) Role(ctx context.Context, key string) (*issue.Role, bool, error) {
	x := &issue.Role{}
	err := r.q.QueryRowContext(ctx, `SELECT key, name FROM roles WHERE key = ?`, key).Scan(&x.Key, &x.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return x, err == nil, err
}

func (r permissionRepo) RoleInUse(ctx context.Context, key string) (bool, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM scheme_grants WHERE role = ?) + (SELECT COUNT(*) FROM project_role_members WHERE role = ?)`,
		key, key).Scan(&n)
	return n > 0, err
}

func (r permissionRepo) groupMembers(ctx context.Context, key string) ([]int64, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT user_id FROM group_members WHERE group_key = ? ORDER BY user_id`, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (r permissionRepo) Groups(ctx context.Context) ([]*issue.Group, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT key, name FROM user_groups ORDER BY key`)
	if err != nil {
		return nil, err
	}
	var out []*issue.Group
	for rows.Next() {
		g := &issue.Group{}
		if err := rows.Scan(&g.Key, &g.Name); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, g := range out {
		if g.Members, err = r.groupMembers(ctx, g.Key); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (r permissionRepo) Group(ctx context.Context, key string) (*issue.Group, bool, error) {
	g := &issue.Group{}
	err := r.q.QueryRowContext(ctx, `SELECT key, name FROM user_groups WHERE key = ?`, key).Scan(&g.Key, &g.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	g.Members, err = r.groupMembers(ctx, key)
	return g, err == nil, err
}

func (r permissionRepo) GroupInUse(ctx context.Context, key string) (bool, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM project_role_members WHERE group_key = ?`, key).Scan(&n)
	return n > 0, err
}

func (r permissionRepo) grants(ctx context.Context) (map[int64]map[string][]string, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT scheme_id, permission, role FROM scheme_grants ORDER BY scheme_id, permission, role`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]map[string][]string{}
	for rows.Next() {
		var id int64
		var p, role string
		if err := rows.Scan(&id, &p, &role); err != nil {
			return nil, err
		}
		if out[id] == nil {
			out[id] = map[string][]string{}
		}
		out[id][p] = append(out[id][p], role)
	}
	return out, rows.Err()
}

func (r permissionRepo) Schemes(ctx context.Context) ([]*issue.PermissionScheme, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT id, name, is_default FROM permission_schemes ORDER BY id`)
	if err != nil {
		return nil, err
	}
	var out []*issue.PermissionScheme
	for rows.Next() {
		s := &issue.PermissionScheme{}
		if err := rows.Scan(&s.ID, &s.Name, &s.Default); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, s)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	g, err := r.grants(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range out {
		s.Grants = g[s.ID]
		if s.Grants == nil {
			s.Grants = map[string][]string{}
		}
	}
	return out, nil
}

func (r permissionRepo) Scheme(ctx context.Context, id int64) (*issue.PermissionScheme, bool, error) {
	all, err := r.Schemes(ctx)
	if err != nil {
		return nil, false, err
	}
	for _, s := range all {
		if s.ID == id {
			return s, true, nil
		}
	}
	return nil, false, nil
}

func (r permissionRepo) SchemeInUse(ctx context.Context, id int64) (bool, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE permission_scheme = ?`, id).Scan(&n)
	return n > 0, err
}

func (r permissionRepo) ProjectScheme(ctx context.Context, project string) (int64, bool, error) {
	var id sql.NullInt64
	err := r.q.QueryRowContext(ctx, `SELECT permission_scheme FROM projects WHERE key = ?`, project).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return id.Int64, err == nil, err
}

func (r permissionRepo) ProjectSchemes(ctx context.Context) (map[string]int64, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT key, permission_scheme FROM projects`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var k string
		var id sql.NullInt64
		if err := rows.Scan(&k, &id); err != nil {
			return nil, err
		}
		out[k] = id.Int64
	}
	return out, rows.Err()
}

func scanMembers(rows *sql.Rows, err error) ([]*issue.ProjectMember, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*issue.ProjectMember{}
	for rows.Next() {
		m := &issue.ProjectMember{}
		if err := rows.Scan(&m.Project, &m.SubjectKind, &m.Subject, &m.Role); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// memberColumns — участник так, как его называет модель: вид и subject (номер пользователя или ключ группы).
const memberColumns = `project, CASE WHEN user_id IS NULL THEN 'group' ELSE 'user' END AS subject_kind,
	COALESCE(group_key, CAST(user_id AS TEXT)) AS subject, role`

func (r permissionRepo) ProjectMembers(ctx context.Context, project string) ([]*issue.ProjectMember, error) {
	return scanMembers(r.q.QueryContext(ctx, `SELECT `+memberColumns+` FROM project_role_members
		WHERE project = ? ORDER BY subject_kind, subject`, project))
}

func (r permissionRepo) Accounts(ctx context.Context) ([]*issue.User, error) {
	return userRepo{r.q}.Users(ctx)
}

func (r permissionRepo) MissingUsers(ctx context.Context, ids []int64) ([]int64, error) {
	var out []int64
	for _, id := range ids {
		var n int
		if err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE id = ?`, id).Scan(&n); err != nil {
			return nil, err
		}
		if n == 0 {
			out = append(out, id)
		}
	}
	return out, nil
}

func (r permissionRepo) UserAuthors(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	q := sqlq.Cat(sqlq.Const(`SELECT id, author FROM users WHERE id IN (`), sqlq.In(ids), sqlq.Const(`)`))
	rows, err := r.q.QueryContext(ctx, q.SQL(), q.Args()...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var a string
		if err := rows.Scan(&id, &a); err != nil {
			return nil, err
		}
		out[id] = a
	}
	return out, rows.Err()
}

func (r permissionRepo) RightsFacts(ctx context.Context, userID int64) (issue.RightsFacts, bool, error) {
	var f issue.RightsFacts
	var role, kind string
	var disabled sql.NullString
	err := r.q.QueryRowContext(ctx, `SELECT role, kind, disabled_at FROM users WHERE id = ?`, userID).Scan(&role, &kind, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return f, false, nil
	}
	if err != nil {
		return f, false, err
	}
	f.Admin = issue.GlobalAdmin(role, kind)
	f.Disabled = disabled.Valid
	ms, err := scanMembers(r.q.QueryContext(ctx, `SELECT `+memberColumns+` FROM project_role_members
		WHERE user_id = ? OR group_key IN (SELECT group_key FROM group_members WHERE user_id = ?)`,
		userID, userID))
	if err != nil {
		return f, false, err
	}
	for _, m := range ms {
		f.Members = append(f.Members, *m)
	}
	if f.Projects, err = r.ProjectSchemes(ctx); err != nil {
		return f, false, err
	}
	err = r.q.QueryRowContext(ctx, `SELECT id FROM permission_schemes WHERE is_default`).Scan(&f.DefaultScheme)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return f, false, err
	}
	g, err := r.grants(ctx)
	if err != nil {
		return f, false, err
	}
	f.Grants = map[int64]map[string][]string{}
	for id, byPerm := range g {
		f.Grants[id] = map[string][]string{}
		for p, roles := range byPerm {
			for _, role := range roles {
				f.Grants[id][role] = append(f.Grants[id][role], p)
			}
		}
	}
	return f, true, nil
}

func (r permissionTx) InsertRole(ctx context.Context, x issue.Role) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO roles(key, name) VALUES (?, ?)`, x.Key, x.Name)
	return err
}

func (r permissionTx) RenameRole(ctx context.Context, key, name string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE roles SET name = ? WHERE key = ?`, name, key)
	return err
}

func (r permissionTx) DeleteRole(ctx context.Context, key string) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM roles WHERE key = ?`, key)
	return err
}

func (r permissionTx) InsertGroup(ctx context.Context, key, name string) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO user_groups(key, name) VALUES (?, ?)`, key, name)
	return err
}

func (r permissionTx) RenameGroup(ctx context.Context, key, name string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE user_groups SET name = ? WHERE key = ?`, name, key)
	return err
}

func (r permissionTx) SetGroupMembers(ctx context.Context, key string, users []int64) error {
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM group_members WHERE group_key = ?`, key); err != nil {
		return err
	}
	for _, id := range users {
		if _, err := r.tx.ExecContext(ctx, `INSERT INTO group_members(group_key, user_id) VALUES (?, ?)`, key, id); err != nil {
			return err
		}
	}
	return nil
}

func (r permissionTx) DeleteGroup(ctx context.Context, key string) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM user_groups WHERE key = ?`, key)
	return err
}

func (r permissionTx) InsertScheme(ctx context.Context, name string) (int64, error) {
	var id int64
	err := r.tx.QueryRowContext(ctx, `INSERT INTO permission_schemes(name, is_default) VALUES (?, ?) RETURNING id`, name, false).Scan(&id)
	return id, err
}

func (r permissionTx) RenameScheme(ctx context.Context, id int64, name string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE permission_schemes SET name = ? WHERE id = ?`, name, id)
	return err
}

func (r permissionTx) MakeDefaultScheme(ctx context.Context, id int64) error {
	// Снять флаг до установки: частичный уникальный индекс не терпит двух схем по умолчанию даже внутри оператора.
	if _, err := r.tx.ExecContext(ctx, `UPDATE permission_schemes SET is_default = ? WHERE is_default AND id <> ?`, false, id); err != nil {
		return err
	}
	_, err := r.tx.ExecContext(ctx, `UPDATE permission_schemes SET is_default = ? WHERE id = ?`, true, id)
	return err
}

func (r permissionTx) SetSchemeGrants(ctx context.Context, id int64, grants map[string][]string) error {
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM scheme_grants WHERE scheme_id = ?`, id); err != nil {
		return err
	}
	for _, p := range issue.Permissions {
		for _, role := range grants[p] {
			if _, err := r.tx.ExecContext(ctx, `INSERT INTO scheme_grants(scheme_id, permission, role) VALUES (?, ?, ?)`, id, p, role); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r permissionTx) DeleteScheme(ctx context.Context, id int64) error {
	_, err := r.tx.ExecContext(ctx, `DELETE FROM permission_schemes WHERE id = ?`, id)
	return err
}

func (r permissionTx) SetProjectScheme(ctx context.Context, project string, id int64) error {
	var v any
	if id != 0 {
		v = id
	}
	_, err := r.tx.ExecContext(ctx, `UPDATE projects SET permission_scheme = ? WHERE key = ?`, v, project)
	return err
}

func (r permissionTx) SetProjectMember(ctx context.Context, m issue.ProjectMember) error {
	var user, group any
	var err error
	if m.SubjectKind == issue.SubjectGroup {
		group = m.Subject
		_, err = r.tx.ExecContext(ctx, `DELETE FROM project_role_members WHERE project = ? AND group_key = ?`, m.Project, group)
	} else {
		id, perr := strconv.ParseInt(m.Subject, 10, 64)
		if perr != nil {
			return perr
		}
		user = id
		_, err = r.tx.ExecContext(ctx, `DELETE FROM project_role_members WHERE project = ? AND user_id = ?`, m.Project, id)
	}
	if err != nil || m.Role == "" {
		return err
	}
	_, err = r.tx.ExecContext(ctx, `INSERT INTO project_role_members(project, user_id, group_key, role) VALUES (?, ?, ?, ?)`,
		m.Project, user, group, m.Role)
	return err
}

func (s *Store) PermissionUnits() issue.PermissionUnits { return permissionUnits{s} }

type permissionUnits struct{ s *Store }

func (r permissionUnits) Write(ctx context.Context, fn func(issue.PermissionUnit) error) error {
	return r.s.Write(ctx, func(tx Tx) error {
		if err := fn(permissionUnit{r.s, tx}); err != nil {
			return err
		}
		return syncLegacyMembers(ctx, tx)
	})
}

// Прежняя project_members — производная от project_role_members, по ней пока идут проверки: есть edit — editor, только browse — viewer, без browse строки нет; из нескольких путей берётся сильнейший ('editor' < 'viewer'). Агентов нет.
const (
	legacyMembersClear = `DELETE FROM project_members`
	legacyMembersFill  = `INSERT INTO project_members(project, user_id, role)
		SELECT project, user_id, MIN(role) FROM (
			SELECT m.project, u.id AS user_id,
				CASE WHEN EXISTS (SELECT 1 FROM scheme_grants g WHERE g.role = m.role AND g.permission = 'edit'
					AND g.scheme_id = COALESCE(p.permission_scheme, (SELECT id FROM permission_schemes WHERE is_default)))
				THEN 'editor' ELSE 'viewer' END AS role
			FROM project_role_members m
			JOIN projects p ON p.key = m.project
			JOIN users u ON u.id = m.user_id
				OR u.id IN (SELECT user_id FROM group_members WHERE group_key = m.group_key)
			WHERE u.kind <> 'agent' AND EXISTS (SELECT 1 FROM scheme_grants g WHERE g.role = m.role AND g.permission = 'browse'
				AND g.scheme_id = COALESCE(p.permission_scheme, (SELECT id FROM permission_schemes WHERE is_default)))
		) x GROUP BY project, user_id`
)

func addKindMembers(ctx context.Context, tx *sql.Tx, project, kind, role string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO project_role_members(project, user_id, role)
		SELECT ?, id, ? FROM users WHERE kind = ? ON CONFLICT DO NOTHING`, project, role, kind); err != nil {
		return err
	}
	return syncLegacyMembers(ctx, tx)
}

func putUserMember(ctx context.Context, tx *sql.Tx, project, username, role string) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM users WHERE username = ? AND disabled_at IS NULL`, username).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM project_role_members WHERE project = ? AND user_id = ?`, project, id); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO project_role_members(project, user_id, role) VALUES (?, ?, ?)`, project, id, role); err != nil {
		return 0, err
	}
	return id, syncLegacyMembers(ctx, tx)
}

func dropUserRoles(ctx context.Context, tx *sql.Tx, userID int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM project_role_members WHERE user_id = ?`, userID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM group_members WHERE user_id = ?`, userID); err != nil {
		return err
	}
	return syncLegacyMembers(ctx, tx)
}

func syncLegacyMembers(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, legacyMembersClear); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, legacyMembersFill)
	return err
}

type permissionUnit struct {
	s  *Store
	tx *sql.Tx
}

func (u permissionUnit) PermissionTx() issue.PermissionTx {
	return permissionTx{permissionRepo{u.tx}, u.tx}
}

func (u permissionUnit) Audit(ctx context.Context, author, subject string, e i18n.M) error {
	return u.s.auditTx(u.tx).Audit(ctx, author, subject, e)
}
