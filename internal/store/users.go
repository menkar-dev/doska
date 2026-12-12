package store

// Пользователи и доступ (DOSKA-174). Пароль хранится только bcrypt-хэшем и не покидает
// этот файл: User не содержит хэша, а JSON-тегов у внутренней строки нет.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/menkar-dev/doska/internal/i18n"
	"golang.org/x/crypto/bcrypt"
)

const (
	roleAdmin  = "admin"
	roleMember = "member"
	RoleEditor = "editor"
	RoleViewer = "viewer"

	OwnerUser = "owner"
	// bcrypt смотрит только первые 72 байта: длиннее — отказ, а не молчаливое усечение.
	maxPassword = 72
	minPassword = 8
)

// bcryptCost поднимать можно, снижается только в тестах.
var bcryptCost = 11

var usernameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,31}$`)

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

type UserInput struct {
	Username string
	Name     string
	Password string
	Role     string
}

func checkPasswordRules(pw string) error {
	if len(pw) < minPassword {
		return i18n.Invalid("err.users.password_short", minPassword)
	}
	if len(pw) > maxPassword {
		return i18n.Invalid("err.users.password_long", maxPassword)
	}
	return nil
}

func hashPassword(pw string) (string, error) {
	if err := checkPasswordRules(pw); err != nil {
		return "", err
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcryptCost)
	return string(h), err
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

const userCols = `id, username, name, role, disabled_at IS NOT NULL, pw_hash <> '', created_at`

type rowScanner interface{ Scan(...any) error }

func scanUser(r rowScanner) (*User, error) {
	u := &User{}
	return u, r.Scan(&u.ID, &u.Username, &u.Name, &u.Role, &u.Disabled, &u.HasPassword, &u.CreatedAt)
}

func NormUsername(v string) string { return strings.ToLower(strings.TrimSpace(v)) }

func userNotFound(who string) error { return i18n.NotFound("err.nf.user", who) }

func (s *Store) Users(ctx context.Context) ([]*User, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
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

func (s *Store) CreateUser(ctx context.Context, in UserInput) (*User, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	name := NormUsername(in.Username)
	if !usernameRE.MatchString(name) {
		return nil, i18n.Invalid("err.users.username")
	}
	role := in.Role
	if role == "" {
		role = roleMember
	}
	if role != roleAdmin && role != roleMember {
		return nil, i18n.Invalid("err.users.role")
	}
	hash, err := hashPassword(in.Password)
	if err != nil {
		return nil, err
	}
	var id int64
	err = s.write(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM users WHERE username = ?`, name).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return i18n.Conflict("err.conflict.user_exists", name)
		}
		// Имя, под которым уже пишет агент, занимать нельзя: оно запёрлось бы для токена и
		// отдало бы пользователю чужие записи.
		if err := tx.QueryRow(`SELECT COUNT(*) FROM entries WHERE author = ?`, name).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return i18n.Conflict("err.conflict.name_is_author", name)
		}
		if err := tx.QueryRow(`INSERT INTO users(username, name, pw_hash, role, created_at) VALUES (?,?,?,?,?) RETURNING id`,
			name, strings.TrimSpace(in.Name), hash, role, s.Stamp()).Scan(&id); err != nil {
			return err
		}
		return s.audit(tx, auditWho(ctx), "user:"+name, ev("au.user_created", name, role))
	})
	if err != nil {
		return nil, err
	}
	return s.UserByID(ctx, id)
}

// EnsureOwner заводит администратора owner без пароля: войти им можно, пока пароль не задан,
// только токеном (см. login), либо сразу с DOSKA_ADMIN_PASSWORD.
func (s *Store) EnsureOwner(ctx context.Context) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM users WHERE username = ?`, OwnerUser).Scan(&n); err != nil || n > 0 {
			return err
		}
		_, err := tx.Exec(`INSERT INTO users(username, name, role, created_at) VALUES (?,?,?,?)`,
			OwnerUser, "Owner", roleAdmin, s.Stamp())
		return err
	})
}

// SetPassword меняет пароль и гасит все входы пользователя.
func (s *Store) SetPassword(ctx context.Context, username, pw string) error {
	hash, err := hashPassword(pw)
	if err != nil {
		return err
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE users SET pw_hash = ? WHERE username = ?`, hash, NormUsername(username))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return userNotFound(username)
		}
		if _, err = tx.Exec(`DELETE FROM sessions WHERE user_id = (SELECT id FROM users WHERE username = ?)`, NormUsername(username)); err != nil {
			return err
		}
		return s.audit(tx, auditWho(ctx), "user:"+NormUsername(username), ev("au.user_password", NormUsername(username)))
	})
}

// SeedOwnerPassword задаёт пароль owner из окружения один раз: если пароль уже есть, не трогает.
func (s *Store) SeedOwnerPassword(ctx context.Context, pw string) (bool, error) {
	u, err := s.UserByName(ctx, OwnerUser)
	if err != nil || u.HasPassword || pw == "" {
		return false, err
	}
	return true, s.SetPassword(ctx, OwnerUser, pw)
}

type UserPatch struct {
	Name     *string
	Role     *string
	Disabled *bool
}

// UpdateUser меняет имя, роль, блокировку. Блокировка отзывает сессии; последнего
// действующего администратора не отключить и не понизить.
func (s *Store) UpdateUser(ctx context.Context, id int64, p UserPatch) (*User, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	if p.Role != nil && *p.Role != roleAdmin && *p.Role != roleMember {
		return nil, i18n.Invalid("err.users.role")
	}
	err := s.write(ctx, func(tx *sql.Tx) error {
		var role string
		var dis sql.NullString
		if err := tx.QueryRow(`SELECT role, disabled_at FROM users WHERE id = ?`, id).Scan(&role, &dis); errors.Is(err, sql.ErrNoRows) {
			return i18n.NotFound("err.nf.user_id", id)
		} else if err != nil {
			return err
		}
		newRole, newDis := role, dis.Valid
		if p.Role != nil {
			newRole = *p.Role
		}
		if p.Disabled != nil {
			newDis = *p.Disabled
		}
		if role == roleAdmin && !dis.Valid && (newRole != roleAdmin || newDis) {
			var others int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled_at IS NULL AND id <> ?`, id).Scan(&others); err != nil {
				return err
			}
			if others == 0 {
				return i18n.Conflict("err.conflict.last_admin")
			}
		}
		if p.Name != nil {
			if _, err := tx.Exec(`UPDATE users SET name = ? WHERE id = ?`, strings.TrimSpace(*p.Name), id); err != nil {
				return err
			}
		}
		if p.Role != nil {
			if _, err := tx.Exec(`UPDATE users SET role = ? WHERE id = ?`, newRole, id); err != nil {
				return err
			}
		}
		if p.Disabled != nil {
			var at any
			if newDis {
				at = s.Stamp()
			}
			if _, err := tx.Exec(`UPDATE users SET disabled_at = ? WHERE id = ?`, at, id); err != nil {
				return err
			}
			if newDis {
				if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
					return err
				}
			}
		}
		return s.audit(tx, auditWho(ctx), fmt.Sprintf("user:%d", id), ev("au.user_changed", int(id), newRole, newDis))
	})
	if err != nil {
		return nil, err
	}
	return s.UserByID(ctx, id)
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

func (s *Store) Members(ctx context.Context, project string) ([]*Member, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	if _, err := s.Project(ctx, project); err != nil {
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

// SetMember задаёт роль пользователя в проекте; пустая роль снимает доступ.
func (s *Store) SetMember(ctx context.Context, project string, userID int64, role string) error {
	if err := RequireAdmin(ctx); err != nil {
		return err
	}
	if role != "" && role != RoleEditor && role != RoleViewer {
		return i18n.Invalid("err.users.project_role")
	}
	if _, err := s.Project(ctx, project); err != nil {
		return err
	}
	if _, err := s.UserByID(ctx, userID); err != nil {
		return err
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM project_members WHERE project = ? AND user_id = ?`, project, userID); err != nil {
			return err
		}
		if role != "" {
			if _, err := tx.Exec(`INSERT INTO project_members(project, user_id, role) VALUES (?,?,?)`, project, userID, role); err != nil {
				return err
			}
		}
		return s.audit(tx, auditWho(ctx), "project:"+project, ev("au.user_access", int(userID), role))
	})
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
	if !p.canSee(project) {
		return i18n.NotFound("err.nf.project", project)
	}
	if !p.canWrite(project) {
		return i18n.Forbidden("err.forbidden.read_only", project)
	}
	return nil
}

func RequireAdmin(ctx context.Context) error {
	if !IsAdmin(ctx) {
		return i18n.Forbidden("err.forbidden.admins_only")
	}
	return nil
}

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
