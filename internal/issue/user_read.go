package issue

import (
	"context"
	"errors"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Правила чтения пользователей: отказ «нет такого», проверка пароля, принципал входа.

// ErrBadLogin — вход не удался: отключённый и несуществующий пользователь, пустой хэш и неверный пароль
// неотличимы для вызывающего.
var ErrBadLogin = errors.New("bad username or password")

// LoadUserByName — пользователь по имени (имя приводится к каноническому виду); нет такого — NotFound.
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

// LoadOwner — строка владельца (kind = owner); её нет только до EnsureOwner.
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

// LoadUser — пользователь по номеру; нет такого — NotFound.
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

// Authenticate проверяет пароль. Хэш сравнивается и у отключённого пользователя, а когда сравнивать нечего,
// время тратит Burn: по времени ответа случаи не различить.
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

// PrincipalFor собирает принципала пользователя: администратор, видимость проектов и права по схемам.
func PrincipalFor(ctx context.Context, r UserRepo, perms PermissionRepo, u *User) (*Principal, error) {
	p := &Principal{UserID: u.ID, Name: u.Username, Admin: u.Role == RoleAdmin, Owner: u.Kind == KindOwner}
	var err error
	if p.Roles, err = r.Memberships(ctx, u.ID); err != nil {
		return nil, err
	}
	p.Rights, err = RightsFor(ctx, perms, u.ID)
	return p, err
}

// WriterFor — пишущий без фильтра чтений (агент по личному токену): записи проверяются по его правам.
func WriterFor(ctx context.Context, perms PermissionRepo, u *User) (*Principal, error) {
	rights, err := RightsFor(ctx, perms, u.ID)
	if err != nil {
		return nil, err
	}
	return &Principal{UserID: u.ID, Name: u.Username, Admin: u.Role == RoleAdmin && !u.Disabled, Owner: u.Kind == KindOwner,
		Rights: rights, ReadAll: true}, nil
}

// RightsFor — права пользователя по схемам; неизвестный — без прав.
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

// ProjectMembers — участники проекта; checkProject отвечает за «проект есть и виден».
func ProjectMembers(ctx context.Context, r UserRepo, checkProject func(context.Context, string) error, project string) ([]*Member, error) {
	if err := checkProject(ctx, project); err != nil {
		return nil, err
	}
	return r.Members(ctx, project)
}

// SessionUser — пользователь живого входа; сессия отключённого пользователя мертва, ошибки чтения — «нет входа».
func SessionUser(ctx context.Context, sessions SessionRepo, users UserRepo, id string, now time.Time) (*User, bool) {
	uid, found, err := sessions.LiveSessionUser(ctx, id, now)
	if err != nil || !found {
		return nil, false
	}
	u, found, err := users.UserByID(ctx, uid)
	if err != nil || !found || u.Disabled {
		return nil, false
	}
	return u, true
}

// CheckPassword — пароль годится по длине.
func CheckPassword(pw string) error {
	if len(pw) < MinPassword {
		return i18n.Invalid("err.users.password_short", MinPassword)
	}
	if len(pw) > MaxPassword {
		return i18n.Invalid("err.users.password_long", MaxPassword)
	}
	return nil
}
