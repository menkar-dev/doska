//go:build !prod

package store

import (
	"context"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
	"golang.org/x/crypto/bcrypt"
)

// Сценарии пользователей для тестов хранилища: прод идёт через service, а тесты пакета не могут
// его импортировать (service зависит от store). Права проверяет сервис, поэтому обёртки зовут RequireAdmin сами.

const (
	roleAdmin  = issue.RoleAdmin
	roleMember = issue.RoleMember
	RoleEditor = issue.RoleEditor
	RoleViewer = issue.RoleViewer

	OwnerUser  = issue.OwnerUser
	SessionTTL = issue.SessionTTL
)

type (
	User         = issue.User
	Member       = issue.Member
	Principal    = issue.Principal
	PrincipalKey = issue.PrincipalKey
	UserInput    = issue.UserInput
	UserPatch    = issue.UserPatch
)

func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return issue.WithPrincipal(ctx, p)
}

func NormUsername(v string) string { return issue.NormUsername(v) }

func RequireAdmin(ctx context.Context) error { return issue.RequireAdmin(IsAdmin(ctx)) }

// FastPasswords — самый дешёвый bcrypt, для тестов других пакетов; возвращает прежнюю цену.
func FastPasswords() (restore func()) {
	old := bcryptCost
	bcryptCost = bcrypt.MinCost
	return func() { bcryptCost = old }
}

func (s *Store) CreateUser(ctx context.Context, in UserInput) (*User, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := issue.CreateUser(ctx, s.UserUnits(), s.Hasher(), in)
	if err != nil {
		return nil, err
	}
	return s.UserByID(ctx, id)
}

func (s *Store) UpdateUser(ctx context.Context, id int64, p UserPatch) (*User, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	if err := issue.UpdateUser(ctx, s.UserUnits(), id, p); err != nil {
		return nil, err
	}
	return s.UserByID(ctx, id)
}

func (s *Store) SetPassword(ctx context.Context, username, pw string) error {
	return issue.SetPasswordOnServer(ctx, s.UserUnits(), s.Hasher(), username, pw, true)
}

func (s *Store) SeedOwnerPassword(ctx context.Context, pw string) (bool, error) {
	return issue.SeedOwnerPassword(ctx, s.UserUnits(), s.UserRepo(), s.Hasher(), pw)
}

func (s *Store) SetMember(ctx context.Context, project string, userID int64, role string) error {
	if err := RequireAdmin(ctx); err != nil {
		return err
	}
	check := func(ctx context.Context, key string) error {
		return issue.RequireProject(ctx, s.ProjectRepo(), key, func(k string) bool { return canSee(ctx, k) })
	}
	return issue.SetMember(ctx, s.UserUnits(), s.UserRepo(), check, project, userID, role)
}

func (s *Store) Users(ctx context.Context) ([]*User, error) {
	if err := RequireAdmin(ctx); err != nil {
		return nil, err
	}
	return s.UserRepo().Users(ctx)
}

func (s *Store) UserByName(ctx context.Context, name string) (*User, error) {
	return issue.LoadUserByName(ctx, s.UserRepo(), name)
}

func (s *Store) UserByID(ctx context.Context, id int64) (*User, error) {
	return issue.LoadUser(ctx, s.UserRepo(), id)
}

func (s *Store) Authenticate(ctx context.Context, username, pw string) (*User, error) {
	return issue.Authenticate(ctx, s.UserRepo(), s.Hasher(), username, pw)
}

func (s *Store) PrincipalFor(ctx context.Context, u *User) (*Principal, error) {
	return issue.PrincipalFor(ctx, s.PermissionRepo(), u)
}

func (s *Store) CreateSession(ctx context.Context, userID int64, issued, expires time.Time) (string, error) {
	return issue.OpenSession(ctx, s.UserUnits(), userID, false, issued, expires)
}

func (s *Store) SessionUser(ctx context.Context, id string, now time.Time) (*User, bool) {
	return issue.SessionUser(ctx, s.SessionRepo(), s.UserRepo(), s.UserUnits(), id, now)
}

func (s *Store) RevokeSession(ctx context.Context, id string) error {
	return issue.CloseSession(ctx, s.UserUnits(), id)
}

// EnsureAgent — агент с ролью Developer во всех проектах, без записи в журнал настроек; есть такой — он же.
func (s *Store) EnsureAgent(ctx context.Context, author string) (*User, error) {
	if u, found, err := s.UserRepo().UserByAuthor(ctx, author); err != nil || found {
		return u, err
	}
	err := s.Write(ctx, func(tx Tx) error {
		id, created, err := userTx{userRepo{tx}, tx, s.Stamp}.InsertAgent(ctx, author)
		if err != nil || !created {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO project_role_members(project, user_id, role)
			SELECT key, ?, ? FROM projects WHERE true ON CONFLICT DO NOTHING`, id, issue.RoleKeyDeveloper); err != nil {
			return err
		}
		return syncLegacyMembers(ctx, tx)
	})
	if err != nil {
		return nil, err
	}
	u, _, err := s.UserRepo().UserByAuthor(ctx, author)
	return u, err
}
