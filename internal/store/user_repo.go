package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Only CredentialsOf returns the password hash.
type userRepo struct{ q Querier }

type userTx struct {
	userRepo
	tx    *sql.Tx
	stamp func() string
}

var (
	_ issue.UserRepo = userRepo{}
	_ issue.UserTx   = userTx{}
)

func (s *Store) UserRepo() issue.UserRepo { return userRepo{s.DB} }

const userCols = `id, username, author, kind, name, role, disabled_at IS NOT NULL, pw_hash <> '', created_at, lang`

type rowScanner interface{ Scan(...any) error }

func scanUser(r rowScanner) (*issue.User, error) {
	u := &issue.User{}
	return u, r.Scan(&u.ID, &u.Username, &u.Author, &u.Kind, &u.Name, &u.Role, &u.Disabled, &u.HasPassword, &u.CreatedAt, &u.Lang)
}

func (r userRepo) Users(ctx context.Context) ([]*issue.User, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT `+userCols+` FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*issue.User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (r userRepo) UserByName(ctx context.Context, username string) (*issue.User, bool, error) {
	return oneUser(r.q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE username = ?`, username))
}

func (r userRepo) UserByID(ctx context.Context, id int64) (*issue.User, bool, error) {
	return oneUser(r.q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

func (r userRepo) UserByAuthor(ctx context.Context, author string) (*issue.User, bool, error) {
	return oneUser(r.q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE author = ?`, author))
}

func (r userRepo) UserByIdentity(ctx context.Context, provider, subject string) (*issue.User, bool, error) {
	return oneUser(r.q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users
		WHERE id = (SELECT user_id FROM user_identities WHERE provider = ? AND subject = ?)`, provider, subject))
}

func (r userRepo) IdentitiesOf(ctx context.Context, userID int64) ([]issue.Identity, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT provider, subject, user_id, created_at FROM user_identities
		WHERE user_id = ? ORDER BY provider, subject`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []issue.Identity{}
	for rows.Next() {
		var i issue.Identity
		if err := rows.Scan(&i.Provider, &i.Subject, &i.UserID, &i.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (r userRepo) OwnerRow(ctx context.Context) (*issue.User, bool, error) {
	return oneUser(r.q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE kind = 'owner'`))
}

func oneUser(row *sql.Row) (*issue.User, bool, error) {
	u, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return u, err == nil, err
}

func (r userRepo) CredentialsOf(ctx context.Context, username string) (issue.Credentials, bool, error) {
	u, found, err := r.UserByName(ctx, username)
	if err != nil || !found {
		return issue.Credentials{}, false, err
	}
	var hash string
	if err := r.q.QueryRowContext(ctx, `SELECT pw_hash FROM users WHERE id = ?`, u.ID).Scan(&hash); err != nil {
		return issue.Credentials{}, false, err
	}
	return issue.Credentials{User: u, Hash: hash}, true, nil
}

func (r userRepo) Memberships(ctx context.Context, userID int64) (map[string]string, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT project, role FROM project_members WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var p, role string
		if err := rows.Scan(&p, &role); err != nil {
			return nil, err
		}
		out[p] = role
	}
	return out, rows.Err()
}

func (r userRepo) Members(ctx context.Context, project string) ([]*issue.Member, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT m.project, m.user_id, u.username, u.name, m.role
		FROM project_members m JOIN users u ON u.id = m.user_id WHERE m.project = ? ORDER BY u.username`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*issue.Member
	for rows.Next() {
		m := &issue.Member{}
		if err := rows.Scan(&m.Project, &m.UserID, &m.Username, &m.Name, &m.Role); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (r userRepo) OtherAdmins(ctx context.Context, except int64) (int, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE (role = 'admin' OR kind = 'owner') AND kind <> 'agent' AND disabled_at IS NULL AND id <> ?`, except).Scan(&n)
	return n, err
}

func (r userRepo) AuthorTaken(ctx context.Context, name string) (bool, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM entries WHERE author = ?) + (SELECT COUNT(*) FROM users WHERE author = ?)`,
		name, name).Scan(&n)
	return n > 0, err
}

func (r userRepo) LastSeen(ctx context.Context) (map[int64]string, error) {
	rows, err := r.q.QueryContext(ctx, `SELECT user_id, MAX(seen) FROM (
			SELECT user_id, last_used_at AS seen FROM api_tokens WHERE last_used_at IS NOT NULL
			UNION ALL SELECT user_id, created_at FROM sessions WHERE user_id IS NOT NULL AND id NOT LIKE 'p%'
			UNION ALL SELECT u.id, MAX(e.at) FROM users u JOIN entries e ON e.author = u.author GROUP BY u.id
		) x GROUP BY user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var at string
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}

func (r userTx) InsertUser(ctx context.Context, username, name, hash, role string) (int64, error) {
	id, err := r.insert(ctx, username, username, issue.KindHuman, name, hash, role)
	if err != nil {
		return 0, err
	}
	return id, r.bindBuiltin(ctx, id)
}

// Agents are left out.
func (r userTx) bindBuiltin(ctx context.Context, id int64) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO user_identities(provider, subject, user_id, created_at)
		SELECT 'builtin', username, id, ? FROM users WHERE id = ? AND kind <> 'agent' ON CONFLICT DO NOTHING`, r.stamp(), id)
	return err
}

func (r userTx) InsertIdentity(ctx context.Context, userID int64, provider, subject string) error {
	_, err := r.tx.ExecContext(ctx, `INSERT INTO user_identities(provider, subject, user_id, created_at) VALUES (?, ?, ?, ?)`,
		provider, subject, userID, r.stamp())
	return err
}

func (r userTx) DeleteIdentity(ctx context.Context, userID int64, provider, subject string) (bool, error) {
	res, err := r.tx.ExecContext(ctx, `DELETE FROM user_identities WHERE user_id = ? AND provider = ? AND subject = ?`,
		userID, provider, subject)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (r userTx) InsertOwnerRow(ctx context.Context, username, author, name string) (int64, error) {
	id, err := r.insert(ctx, username, author, issue.KindOwner, name, "", issue.RoleAdmin)
	if err != nil {
		return 0, err
	}
	return id, r.bindBuiltin(ctx, id)
}

// AgentUsername is the login of an agent row. "~" fails the check of a person's name, so nobody can take it.
func AgentUsername(author string) string {
	h := sha256.Sum256([]byte(author))
	return "~" + hex.EncodeToString(h[:8])
}

func (r userTx) InsertAgent(ctx context.Context, author string) (int64, bool, error) {
	var id int64
	err := r.tx.QueryRowContext(ctx, `INSERT INTO users(username, author, kind, name, role, created_at) VALUES (?,?,?,?,?,?)
		ON CONFLICT DO NOTHING RETURNING id`, AgentUsername(author), author, issue.KindAgent, author, issue.RoleMember, r.stamp()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

func (r userTx) insert(ctx context.Context, username, author, kind, name, hash, role string) (int64, error) {
	var id int64
	err := r.tx.QueryRowContext(ctx, `INSERT INTO users(username, author, kind, name, pw_hash, role, created_at) VALUES (?,?,?,?,?,?,?) RETURNING id`,
		username, author, kind, name, hash, role, r.stamp()).Scan(&id)
	return id, err
}

func (r userTx) SetUserName(ctx context.Context, id int64, name string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE users SET name = ? WHERE id = ?`, name, id)
	return err
}

func (r userTx) SetUserLang(ctx context.Context, id int64, lang string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE users SET lang = ? WHERE id = ?`, lang, id)
	return err
}

func (r userTx) SetUserRole(ctx context.Context, id int64, role string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE users SET role = ? WHERE id = ?`, role, id)
	return err
}

func (r userTx) SetUserDisabled(ctx context.Context, id int64, disabled bool) error {
	var at any
	if disabled {
		at = r.stamp()
	}
	_, err := r.tx.ExecContext(ctx, `UPDATE users SET disabled_at = ? WHERE id = ?`, at, id)
	return err
}

func (r userTx) SetPasswordHash(ctx context.Context, id int64, hash string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE users SET pw_hash = ? WHERE id = ?`, hash, id)
	if err != nil {
		return err
	}
	return r.bindBuiltin(ctx, id)
}

// project_role_members is the truth; project_members is derived in the same transaction.
func (r userTx) ReplaceMember(ctx context.Context, project string, user int64, role string) error {
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM project_role_members WHERE project = ? AND user_id = ?`,
		project, user); err != nil {
		return err
	}
	if role != "" {
		key := issue.RoleKeyViewer
		if role == issue.RoleEditor {
			key = issue.RoleKeyDeveloper
		}
		if _, err := r.tx.ExecContext(ctx, `INSERT INTO project_role_members(project, user_id, role) VALUES (?, ?, ?)`,
			project, user, key); err != nil {
			return err
		}
	}
	return syncLegacyMembers(ctx, r.tx)
}

func (r userTx) DirectMember(ctx context.Context, project string, user int64) (string, string, error) {
	var role string
	var edit, browse int
	err := r.tx.QueryRowContext(ctx, `SELECT m.role,
			(SELECT COUNT(*) FROM scheme_grants g WHERE g.role = m.role AND g.permission = 'edit'
				AND g.scheme_id = COALESCE(p.permission_scheme, (SELECT id FROM permission_schemes WHERE is_default))),
			(SELECT COUNT(*) FROM scheme_grants g WHERE g.role = m.role AND g.permission = 'browse'
				AND g.scheme_id = COALESCE(p.permission_scheme, (SELECT id FROM permission_schemes WHERE is_default)))
		FROM project_role_members m JOIN projects p ON p.key = m.project
		WHERE m.project = ? AND m.user_id = ?`, project, user).Scan(&role, &edit, &browse)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	legacy := ""
	switch {
	case browse > 0 && edit > 0:
		legacy = issue.RoleEditor
	case browse > 0:
		legacy = issue.RoleViewer
	}
	return role, legacy, err
}

// Roles, tokens and profile go by foreign keys.
func deleteAgentRow(ctx context.Context, tx *sql.Tx, id int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ? AND kind = 'agent'`, id)
	return err
}

func (s *Store) UserUnits() issue.UserUnits { return userUnits{s} }

type userUnits struct{ s *Store }

func (r userUnits) Write(ctx context.Context, fn func(issue.UserUnit) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(userUnit{r.s, tx}) })
}

type userUnit struct {
	s  *Store
	tx *sql.Tx
}

func (u userUnit) UserTx() issue.UserTx { return userTx{userRepo{u.tx}, u.tx, u.s.Stamp} }

func (u userUnit) SessionTx() issue.SessionTx { return sessionTx{sessionRepo{u.tx}, u.tx} }

func (u userUnit) SecondStepTx() issue.SecondStepTx {
	return secondStepTx{secondStepRepo{u.tx}, u.tx}
}

func (u userUnit) TokenTx() issue.TokenTx { return tokenTx{tokenRepo{u.tx}, u.tx} }

func (u userUnit) Audit(ctx context.Context, author, subject string, e i18n.M) error {
	return u.s.auditTx(u.tx).Audit(ctx, author, subject, e)
}

// Also stores the owner's signature from the directory.
func (s *Store) EnsureOwner(ctx context.Context) error {
	return issue.EnsureOwner(ctx, s.UserUnits(), s.UserRepo())
}
