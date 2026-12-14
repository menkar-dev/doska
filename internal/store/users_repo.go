package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"golang.org/x/crypto/bcrypt"
)

// Репозиторий пользователей: читает и пишет строки users, sessions и project_members, решений в нём нет — они
// в internal/issue (users.go). Пароль хранится только bcrypt-хэшем и не покидает этот файл.

// UserRepo — порт сценариев пользователей.
func (s *Store) UserRepo() issue.UserRepo { return userRepo{s} }

type userRepo struct{ s *Store }

func (r userRepo) RequireAdmin(ctx context.Context) error { return issue.RequireAdmin(IsAdmin(ctx)) }

func (r userRepo) Hash(pw string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcryptCost)
	return string(h), err
}

// Who — кто меняет настройки: вошедший или пусто (токен, CLI — «владелец»).
func (r userRepo) Who(ctx context.Context) string {
	if p := PrincipalOf(ctx); p != nil {
		return p.Name
	}
	return ""
}

func (r userRepo) CheckProject(ctx context.Context, key string) error {
	_, err := r.s.Project(ctx, key)
	return err
}

func (r userRepo) CheckUser(ctx context.Context, id int64) error {
	_, err := r.s.UserByID(ctx, id)
	return err
}

func (r userRepo) HasPassword(ctx context.Context, username string) (bool, error) {
	u, err := r.s.UserByName(ctx, username)
	if err != nil {
		return false, err
	}
	return u.HasPassword, nil
}

func (r userRepo) Write(ctx context.Context, fn func(issue.UserTx) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(userUnit{r.s, tx}) })
}

type userUnit struct {
	s  *Store
	tx *sql.Tx
}

func (u userUnit) UsernameTaken(ctx context.Context, name string) (bool, error) {
	var n int
	err := u.tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE username = ?`, name).Scan(&n)
	return n > 0, err
}

func (u userUnit) AuthorTaken(ctx context.Context, name string) (bool, error) {
	var n int
	err := u.tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE author = ?`, name).Scan(&n)
	return n > 0, err
}

func (u userUnit) InsertUser(ctx context.Context, username, name, hash, role string) (int64, error) {
	var id int64
	err := u.tx.QueryRowContext(ctx, `INSERT INTO users(username, name, pw_hash, role, created_at) VALUES (?,?,?,?,?) RETURNING id`,
		username, name, hash, role, u.s.Stamp()).Scan(&id)
	return id, err
}

func (u userUnit) UserState(ctx context.Context, id int64) (role string, disabled, found bool, err error) {
	var dis sql.NullString
	err = u.tx.QueryRowContext(ctx, `SELECT role, disabled_at FROM users WHERE id = ?`, id).Scan(&role, &dis)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, false, nil
	}
	return role, dis.Valid, err == nil, err
}

func (u userUnit) OtherAdmins(ctx context.Context, except int64) (int, error) {
	var n int
	err := u.tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled_at IS NULL AND id <> ?`, except).Scan(&n)
	return n, err
}

func (u userUnit) SetUserName(ctx context.Context, id int64, name string) error {
	_, err := u.tx.ExecContext(ctx, `UPDATE users SET name = ? WHERE id = ?`, name, id)
	return err
}

func (u userUnit) SetUserRole(ctx context.Context, id int64, role string) error {
	_, err := u.tx.ExecContext(ctx, `UPDATE users SET role = ? WHERE id = ?`, role, id)
	return err
}

func (u userUnit) SetUserDisabled(ctx context.Context, id int64, disabled bool) error {
	var at any
	if disabled {
		at = u.s.Stamp()
	}
	_, err := u.tx.ExecContext(ctx, `UPDATE users SET disabled_at = ? WHERE id = ?`, at, id)
	return err
}

func (u userUnit) RevokeSessions(ctx context.Context, id int64) error {
	_, err := u.tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ?`, id)
	return err
}

func (u userUnit) SetPasswordHash(ctx context.Context, username, hash string) (bool, error) {
	res, err := u.tx.ExecContext(ctx, `UPDATE users SET pw_hash = ? WHERE username = ?`, hash, username)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	_, err = u.tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = (SELECT id FROM users WHERE username = ?)`, username)
	return true, err
}

func (u userUnit) ReplaceMember(ctx context.Context, project string, user int64, role string) error {
	if _, err := u.tx.ExecContext(ctx, `DELETE FROM project_members WHERE project = ? AND user_id = ?`, project, user); err != nil {
		return err
	}
	if role == "" {
		return nil
	}
	_, err := u.tx.ExecContext(ctx, `INSERT INTO project_members(project, user_id, role) VALUES (?,?,?)`, project, user, role)
	return err
}

func (u userUnit) Audit(ctx context.Context, author, subject string, e i18n.M) error {
	return u.s.audit(ctx, u.tx, author, subject, e)
}
