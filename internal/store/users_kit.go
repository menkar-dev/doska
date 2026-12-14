//go:build !prod

package store

import (
	"context"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
	"golang.org/x/crypto/bcrypt"
)

// Сценарии пользователей и уведомлений для тестов хранилища: прод идёт через service, а тесты пакета не могут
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
	return issue.SetPassword(ctx, s.UserUnits(), s.Hasher(), username, pw)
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
	return issue.PrincipalFor(ctx, s.UserRepo(), u)
}

func (s *Store) CreateSession(ctx context.Context, userID int64, issued, expires time.Time) (string, error) {
	return issue.OpenSession(ctx, s.UserUnits(), userID, issued, expires)
}

func (s *Store) SessionUser(ctx context.Context, id string, now time.Time) (*User, bool) {
	return issue.SessionUser(ctx, s.SessionRepo(), s.UserRepo(), id, now)
}

func (s *Store) RevokeSession(ctx context.Context, id string) error {
	return issue.CloseSession(ctx, s.UserUnits(), id)
}

func (s *Store) MarkRead(ctx context.Context, who string, ids []int64, all bool) (int, error) {
	return issue.MarkRead(ctx, s.NotifyRepo(), who, ids, all)
}

func (s *Store) Watch(ctx context.Context, taskID int64, who string, on bool) ([]Watcher, error) {
	return issue.Watch(ctx, s.NotifyRepo(), taskID, who, on)
}
