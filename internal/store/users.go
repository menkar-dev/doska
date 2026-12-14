package store

// Пользователи и доступ (DOSKA-174). Пароль хранится только bcrypt-хэшем и не покидает
// этот файл: User не содержит хэша, а JSON-тегов у внутренней строки нет.

import (
	"context"
	"database/sql"
	"errors"
	"sync"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"golang.org/x/crypto/bcrypt"
)

const (
	roleAdmin  = issue.RoleAdmin
	roleMember = issue.RoleMember
	RoleEditor = issue.RoleEditor
	RoleViewer = issue.RoleViewer

	OwnerUser = "owner"
)

// bcryptCost поднимать можно, снижается только в тестах.
var bcryptCost = 11

type User struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	Disabled    bool   `json:"disabled"`
	HasPassword bool   `json:"has_password"`
	CreatedAt   string `json:"created_at"`
}

type Member struct {
	Project  string `json:"project"`
	UserID   int64  `json:"user_id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Role     string `json:"role"`
}

type (
	UserInput = issue.UserInput
	UserPatch = issue.UserPatch
)

const userCols = `id, username, name, role, disabled_at IS NOT NULL, pw_hash <> '', created_at`

type rowScanner interface{ Scan(...any) error }

func scanUser(r rowScanner) (*User, error) {
	u := &User{}
	return u, r.Scan(&u.ID, &u.Username, &u.Name, &u.Role, &u.Disabled, &u.HasPassword, &u.CreatedAt)
}

// dummyHash выравнивает время ответа «нет такого пользователя» и «пароль не тот»; считается
// при первом входе, а не при каждом запуске процесса.
var (
	dummyOnce sync.Once
	dummyHash []byte
)

func dummyCompare(pw string) {
	dummyOnce.Do(func() { dummyHash, _ = bcrypt.GenerateFromPassword([]byte("doska-no-such-user"), bcryptCost) })
	bcrypt.CompareHashAndPassword(dummyHash, []byte(pw))
}

func NormUsername(v string) string { return issue.NormUsername(v) }

func userNotFound(who string) error { return i18n.NotFound("err.nf.user", who) }

// Users — все пользователи; кому их показывать, решает сервис.
func (s *Store) Users(ctx context.Context) ([]*User, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+userCols+` FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) UserByName(ctx context.Context, name string) (*User, error) {
	u, err := scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE username = ?`, NormUsername(name)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, userNotFound(name)
	}
	return u, err
}

func (s *Store) UserByID(ctx context.Context, id int64) (*User, error) {
	u, err := scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, i18n.NotFound("err.nf.user_id", id)
	}
	return u, err
}

// EnsureOwner заводит администратора owner без пароля: войти им можно, пока пароль не задан,
// только токеном (см. login), либо сразу с DOSKA_ADMIN_PASSWORD.
func (s *Store) EnsureOwner(ctx context.Context) error {
	return s.Write(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE username = ?`, OwnerUser).Scan(&n); err != nil || n > 0 {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO users(username, name, role, created_at) VALUES (?,?,?,?)`,
			OwnerUser, "Owner", roleAdmin, s.Stamp())
		return err
	})
}

var errBadLogin = errors.New("bad username or password")

// Authenticate проверяет пароль. Отключённый и несуществующий пользователь, пустой хэш и
// неверный пароль неотличимы для вызывающего.
func (s *Store) Authenticate(ctx context.Context, username, pw string) (*User, error) {
	var hash string
	u, err := scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE username = ?`, NormUsername(username)))
	if err == nil {
		err = s.DB.QueryRowContext(ctx, `SELECT pw_hash FROM users WHERE id = ?`, u.ID).Scan(&hash)
	}
	if err != nil || hash == "" {
		dummyCompare(pw)
		return nil, errBadLogin
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) != nil || u.Disabled {
		return nil, errBadLogin
	}
	return u, nil
}

// Memberships — роли пользователя по проектам.
func (s *Store) Memberships(ctx context.Context, userID int64) (map[string]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT project, role FROM project_members WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var p, r string
		if err := rows.Scan(&p, &r); err != nil {
			return nil, err
		}
		out[p] = r
	}
	return out, rows.Err()
}

// Members — участники проекта; кому их показывать, решает сервис.
func (s *Store) Members(ctx context.Context, project string) ([]*Member, error) {
	if err := s.CheckProject(ctx, project); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT m.project, m.user_id, u.username, u.name, m.role
		FROM project_members m JOIN users u ON u.id = m.user_id WHERE m.project = ? ORDER BY u.username`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Member
	for rows.Next() {
		m := &Member{}
		if err := rows.Scan(&m.Project, &m.UserID, &m.Username, &m.Name, &m.Role); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Принципал — кто выполняет запрос. Его нет в контексте у токена, у открытого loopback и у
// внутренних вызовов: они видят всё. Принципал есть у каждого входа по cookie.
type Principal struct {
	UserID int64
	Name   string
	Admin  bool
	Roles  map[string]string // проект -> editor|viewer
}

type PrincipalKey struct{}

func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, PrincipalKey{}, p)
}

func PrincipalOf(ctx context.Context) *Principal {
	p, _ := ctx.Value(PrincipalKey{}).(*Principal)
	return p
}

// Единая проверка доступа. Задача без проекта — только администратору.
func (p *Principal) canSee(project string) bool {
	return p == nil || p.Admin || p.Roles[project] != ""
}

func (p *Principal) canWrite(project string) bool {
	return p == nil || p.Admin || p.Roles[project] == RoleEditor
}

func canSee(ctx context.Context, project string) bool { return PrincipalOf(ctx).canSee(project) }

// CanSee — видит ли читающий проект.
func CanSee(ctx context.Context, project string) bool { return canSee(ctx, project) }

// IsAdmin — настройки, пользователи, спринты, релизы.
func IsAdmin(ctx context.Context) bool {
	p := PrincipalOf(ctx)
	return p == nil || p.Admin
}

// visibleProjects — ключи видимых проектов; nil — ограничения нет.
func visibleProjects(ctx context.Context) []string {
	p := PrincipalOf(ctx)
	if p == nil || p.Admin {
		return nil
	}
	out := make([]string, 0, len(p.Roles))
	for k := range p.Roles {
		out = append(out, k)
	}
	return out
}

// requireWrite: 404 для невидимого проекта, 403 для viewer.
func requireWrite(ctx context.Context, project string) error {
	p := PrincipalOf(ctx)
	return issue.RequireWrite(p.canSee(project), p.canWrite(project), project)
}

func RequireAdmin(ctx context.Context) error { return issue.RequireAdmin(IsAdmin(ctx)) }

// PrincipalFor собирает принципала пользователя из базы.
func (s *Store) PrincipalFor(ctx context.Context, u *User) (*Principal, error) {
	p := &Principal{UserID: u.ID, Name: u.Username, Admin: u.Role == roleAdmin}
	var err error
	p.Roles, err = s.Memberships(ctx, u.ID)
	return p, err
}

// auditWho — кто меняет настройки: вошедший или пусто (токен, CLI — «владелец»).
func auditWho(ctx context.Context) string {
	if p := PrincipalOf(ctx); p != nil {
		return p.Name
	}
	return ""
}
