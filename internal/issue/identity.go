package issue

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Привязки личностей: вход от провайдера находит пользователя только по паре (provider, subject). По логину
// никого не сопоставляют и учётку не заводят — первую привязку к внешнему провайдеру делает администратор.

// У встроенных провайдеров одна привязка — builtin, её ведёт справочник.
const (
	ProviderBuiltin = "builtin"
	ProviderLegacy  = "legacy"
)

// Identity — привязка личности к пользователю.
type Identity struct {
	Provider  string
	Subject   string
	UserID    int64
	CreatedAt string
}

var providerRE = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

const maxSubject = 255

// LoginUser — учётная запись, которой принадлежит личность; found == false — входить некому: привязки нет,
// пользователь отключён, это агент, или владельца назвал внешний провайдер.
func LoginUser(ctx context.Context, users UserRepo, provider, subject string) (*User, bool, error) {
	key := provider
	if key == ProviderLegacy {
		key = ProviderBuiltin
	}
	u, found, err := users.UserByIdentity(ctx, key, strings.TrimSpace(subject))
	if err != nil || !found || u.Disabled || u.Kind == KindAgent || u.Kind == KindOwner && key != ProviderBuiltin {
		return nil, false, err
	}
	return u, true, nil
}

// Identities — привязки пользователя.
func Identities(ctx context.Context, users UserRepo, userID int64) ([]Identity, error) {
	if _, err := identityUser(ctx, users, userID); err != nil {
		return nil, err
	}
	return users.IdentitiesOf(ctx, userID)
}

func identityUser(ctx context.Context, users UserRepo, id int64) (*User, error) {
	u, found, err := users.UserByID(ctx, id)
	if err == nil && !found {
		err = i18n.NotFound("err.nf.user", id)
	}
	return u, err
}

// checkExternal — привязку руками получает только внешний провайдер: builtin ведёт справочник, иначе паролем
// одного логина входили бы в чужую учётку.
func checkExternal(provider, subject string) (string, error) {
	if !providerRE.MatchString(provider) || provider == ProviderBuiltin || provider == ProviderLegacy {
		return "", i18n.Invalid("err.identity.provider", provider)
	}
	subject = strings.TrimSpace(subject)
	if subject == "" || len(subject) > maxSubject {
		return "", i18n.Invalid("err.identity.subject", maxSubject)
	}
	return subject, nil
}

// BindIdentity привязывает личность внешнего провайдера к пользователю; та же привязка повторно — без изменений.
func BindIdentity(ctx context.Context, units UserUnits, userID int64, provider, subject string) error {
	subject, err := checkExternal(provider, subject)
	if err != nil {
		return err
	}
	return units.Write(ctx, func(u UserUnit) error {
		users := u.UserTx()
		user, err := identityUser(ctx, users, userID)
		if err != nil {
			return err
		}
		if user.Kind != KindHuman {
			return i18n.Invalid("err.identity.kind", user.Username)
		}
		cur, found, err := users.UserByIdentity(ctx, provider, subject)
		if err != nil {
			return err
		}
		if found {
			if cur.ID == userID {
				return nil
			}
			return i18n.Conflict("err.conflict.identity", provider, subject)
		}
		if err := users.InsertIdentity(ctx, userID, provider, subject); err != nil {
			return err
		}
		if err := dropLauncher(ctx, u, user); err != nil {
			return err
		}
		return u.Audit(ctx, AuditWho(ctx), "user:"+user.Username, Ev("au.identity_bound", user.Username, provider, strconv.Quote(subject)))
	})
}

// UnbindIdentity снимает привязку; вошедших этим провайдером гасит.
func UnbindIdentity(ctx context.Context, units UserUnits, userID int64, provider, subject string) error {
	subject, err := checkExternal(provider, subject)
	if err != nil {
		return err
	}
	return units.Write(ctx, func(u UserUnit) error {
		users := u.UserTx()
		user, err := identityUser(ctx, users, userID)
		if err != nil {
			return err
		}
		removed, err := users.DeleteIdentity(ctx, userID, provider, subject)
		if err != nil {
			return err
		}
		if !removed {
			return i18n.NotFound("err.nf.identity", provider, subject)
		}
		if err := u.SessionTx().DeleteUserSessions(ctx, userID); err != nil {
			return err
		}
		return u.Audit(ctx, AuditWho(ctx), "user:"+user.Username, Ev("au.identity_unbound", user.Username, provider, strconv.Quote(subject)))
	})
}
