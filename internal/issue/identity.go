package issue

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// A user is found by (provider, subject) only: no matching by login and no account is created.

const (
	ProviderBuiltin = "builtin"
	ProviderLegacy  = "legacy"
)

type Identity struct {
	Provider  string
	Subject   string
	UserID    int64
	CreatedAt string
}

var providerRE = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

const maxSubject = 255

// found is also false for a disabled user, an agent, and owner named by an external provider.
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

// Otherwise the password of one login would open another account.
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

// Also ends the sessions opened through that provider.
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
