package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// userRepo — чтения пользователей и участников проектов: запросы и сборка модели из строк, правил, прав и
// проверки пароля нет. Хэш пароля лежит как есть и отдаётся только CredentialsOf. Записей у него нет по типу:
// пишет только userTx.
type userRepo struct{ q Querier }

// userTx — репозиторий над транзакцией единицы работы: чтения видят её записи, записи идут в неё.
type userTx struct {
	userRepo
	tx    *sql.Tx
	stamp func() string
}

var (
	_ issue.UserRepo = userRepo{}
	_ issue.UserTx   = userTx{}
)

// UserRepo — чтения пользователей для сервисного слоя.
func (s *Store) UserRepo() issue.UserRepo { return userRepo{s.DB} }

const userCols = `id, username, name, role, disabled_at IS NOT NULL, pw_hash <> '', created_at`

type rowScanner interface{ Scan(...any) error }

func scanUser(r rowScanner) (*issue.User, error) {
	u := &issue.User{}
	return u, r.Scan(&u.ID, &u.Username, &u.Name, &u.Role, &u.Disabled, &u.HasPassword, &u.CreatedAt)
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
	u, err := scanUser(r.q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE username = ?`, username))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return u, err == nil, err
}

func (r userRepo) UserByID(ctx context.Context, id int64) (*issue.User, bool, error) {
	u, err := scanUser(r.q.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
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
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled_at IS NULL AND id <> ?`, except).Scan(&n)
	return n, err
}

func (r userRepo) AuthorTaken(ctx context.Context, name string) (bool, error) {
	var n int
	err := r.q.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE author = ?`, name).Scan(&n)
	return n > 0, err
}

func (r userTx) InsertUser(ctx context.Context, username, name, hash, role string) (int64, error) {
	var id int64
	err := r.tx.QueryRowContext(ctx, `INSERT INTO users(username, name, pw_hash, role, created_at) VALUES (?,?,?,?,?) RETURNING id`,
		username, name, hash, role, r.stamp()).Scan(&id)
	return id, err
}

func (r userTx) SetUserName(ctx context.Context, id int64, name string) error {
	_, err := r.tx.ExecContext(ctx, `UPDATE users SET name = ? WHERE id = ?`, name, id)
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
	return err
}

func (r userTx) ReplaceMember(ctx context.Context, project string, user int64, role string) error {
	if _, err := r.tx.ExecContext(ctx, `DELETE FROM project_members WHERE project = ? AND user_id = ?`, project, user); err != nil {
		return err
	}
	if role == "" {
		return nil
	}
	_, err := r.tx.ExecContext(ctx, `INSERT INTO project_members(project, user_id, role) VALUES (?,?,?)`, project, user, role)
	return err
}

// UserUnits — граница транзакции записей пользователей и входов.
func (s *Store) UserUnits() issue.UserUnits { return userUnits{s} }

type userUnits struct{ s *Store }

func (r userUnits) Write(ctx context.Context, fn func(issue.UserUnit) error) error {
	return r.s.Write(ctx, func(tx Tx) error { return fn(userUnit{r.s, tx}) })
}

// userUnit раздаёт репозитории одной транзакции; журнал настроек пишет хранилище.
type userUnit struct {
	s  *Store
	tx *sql.Tx
}

func (u userUnit) UserTx() issue.UserTx { return userTx{userRepo{u.tx}, u.tx, u.s.Stamp} }

func (u userUnit) SessionTx() issue.SessionTx { return sessionTx{sessionRepo{u.tx}, u.tx} }

func (u userUnit) Audit(ctx context.Context, author, subject string, e i18n.M) error {
	return u.s.auditTx(u.tx).Audit(ctx, author, subject, e)
}

// EnsureOwner — посев владельца при открытии базы.
func (s *Store) EnsureOwner(ctx context.Context) error { return issue.EnsureOwner(ctx, s.UserUnits()) }
