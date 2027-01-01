package issue

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// A disabled or missing user, an empty hash and a wrong password look the same to the caller.
var ErrBadLogin = errors.New("bad username or password")

func LoadUserByName(ctx context.Context, r UserRepo, name string) (*User, error) {
	u, found, err := r.UserByName(ctx, NormUsername(name))
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, i18n.NotFound("err.nf.user", name)
	}
	return u, nil
}

// Missing only before EnsureOwner.
func LoadOwner(ctx context.Context, r UserRepo) (*User, error) {
	u, found, err := r.OwnerRow(ctx)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, i18n.NotFound("err.nf.user", OwnerUser)
	}
	return u, nil
}

func LoadUser(ctx context.Context, r UserRepo, id int64) (*User, error) {
	u, found, err := r.UserByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, i18n.NotFound("err.nf.user_id", id)
	}
	return u, nil
}

// A disabled user's hash is compared too and Burn covers a missing one, so timing tells nothing apart.
func Authenticate(ctx context.Context, r UserRepo, h PasswordHasher, username, pw string) (*User, error) {
	c, found, err := r.CredentialsOf(ctx, NormUsername(username))
	if err != nil || !found || c.Hash == "" {
		h.Burn(pw)
		return nil, ErrBadLogin
	}
	if !h.Verify(c.Hash, pw) || c.User.Disabled || c.User.Kind == KindAgent {
		return nil, ErrBadLogin
	}
	return c.User, nil
}

func PrincipalFor(ctx context.Context, perms PermissionRepo, u *User) (*Principal, error) {
	rights, err := RightsFor(ctx, perms, u.ID)
	if err != nil {
		return nil, err
	}
	return &Principal{UserID: u.ID, Name: u.Username, Author: u.Author, Admin: u.IsAdmin(), Owner: u.Kind == KindOwner,
		Rights: rights}, nil
}

func RightsFor(ctx context.Context, perms PermissionRepo, userID int64) (*Rights, error) {
	f, found, err := perms.RightsFacts(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !found {
		f = RightsFacts{Disabled: true}
	}
	return ComputeRights(f), nil
}

func ProjectMembers(ctx context.Context, r UserRepo, checkProject func(context.Context, string) error, project string) ([]*Member, error) {
	if err := checkProject(ctx, project); err != nil {
		return nil, err
	}
	return r.Members(ctx, project)
}

// A disabled user's session is dead; read errors mean not signed in.
func SessionUser(ctx context.Context, sessions SessionRepo, users UserRepo, units UserUnits, id string, now time.Time) (*User, bool) {
	if strings.HasPrefix(id, knownMarkPrefix) || strings.HasPrefix(id, pendingPrefix) {
		return nil, false
	}
	u, s, ok := liveUser(ctx, sessions, users, id, now)
	if !ok {
		return nil, false
	}
	slideSession(ctx, units, s, now)
	return u, true
}

func KnownMarkUser(ctx context.Context, sessions SessionRepo, users UserRepo, id string, now time.Time) (*User, bool) {
	if !strings.HasPrefix(id, knownMarkPrefix) {
		return nil, false
	}
	u, _, ok := liveUser(ctx, sessions, users, id, now)
	return u, ok
}

func liveUser(ctx context.Context, sessions SessionRepo, users UserRepo, id string, now time.Time) (*User, Session, bool) {
	s, found, err := sessions.LiveSession(ctx, id, now)
	if err != nil || !found {
		return nil, s, false
	}
	u, found, err := users.UserByID(ctx, s.UserID)
	if err != nil || !found || u.Disabled {
		return nil, s, false
	}
	return u, s, true
}

// A failed write does not cancel the sign-in.
func slideSession(ctx context.Context, units UserUnits, s Session, now time.Time) {
	want := now.Add(SessionIdle)
	if limit := s.CreatedAt.Add(SessionTTL); limit.Before(want) {
		want = limit
	}
	if d := want.Sub(s.ExpiresAt); d > sessionRefresh || d < -sessionRefresh {
		if err := units.Write(ctx, func(u UserUnit) error { return u.SessionTx().SetSessionExpiry(ctx, s.ID, want) }); err != nil {
			log.Printf("вход: срок не продлён: %v", err)
		}
	}
}

func CheckPassword(pw string, admin bool) error {
	shortest := MinPassword
	if admin {
		shortest = MinAdminPassword
	}
	if len(pw) < shortest {
		return i18n.Invalid("err.users.password_short", shortest)
	}
	if len(pw) > MaxPassword {
		return i18n.Invalid("err.users.password_long", MaxPassword)
	}
	return nil
}
