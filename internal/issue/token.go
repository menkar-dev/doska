package issue

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Токен — «dsk_<prefix>_<secret>»: prefix ищет строку, secret — 32 случайных байта, хранится только его SHA-256 и сравнивается за постоянное время.

const (
	TokenScheme  = "dsk_"
	tokenPrefix  = 6  // байт (12 hex)
	tokenSecret  = 32 // байт (64 hex)
	maxTokenName = 64
	// Иначе каждый запрос агента стал бы записью в базу.
	TokenTouchEvery = time.Minute
)

type APIToken struct {
	ID         int64
	UserID     int64
	Name       string
	Prefix     string
	CreatedAt  string
	LastUsedAt string
	ExpiresAt  string
	RevokedAt  string
}

type IssuedToken struct {
	Token  *APIToken
	Secret string
}

type LegacyUse struct {
	Author    string
	Requests  int64
	FirstSeen string
	LastSeen  string
}

// Общий токен так не проверяется.
func LooksLikePersonalToken(v string) bool { return strings.HasPrefix(v, TokenScheme) }

func parseToken(v string) (prefix, secret string, ok bool) { return splitToken(TokenScheme, v) }

func splitToken(scheme, v string) (prefix, secret string, ok bool) {
	rest, ok := strings.CutPrefix(v, scheme)
	if !ok {
		return "", "", false
	}
	prefix, secret, ok = strings.Cut(rest, "_")
	if !ok || len(prefix) != 2*tokenPrefix || len(secret) != 2*tokenSecret {
		return "", "", false
	}
	return prefix, secret, true
}

// Секрет случайный и длинный: соль и медленный хэш не нужны.
func hashSecret(secret string) string {
	h := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(h[:])
}

func randHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Учётной записи owner токен не выдаётся: от его имени пишет только интерфейс. expires в прошлом — отказ.
func IssueToken(ctx context.Context, units UserUnits, r UserRepo, userID int64, name, expires string, now time.Time) (*IssuedToken, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > maxTokenName {
		return nil, i18n.Invalid("err.tokens.name", maxTokenName)
	}
	exp := ""
	if expires = strings.TrimSpace(expires); expires != "" {
		t, err := time.Parse(TimeLayout, expires)
		if err != nil {
			if t, err = time.Parse(DateLayout, expires); err != nil {
				return nil, i18n.Invalid("err.tokens.expires", expires)
			}
			t = t.Add(24 * time.Hour) // дата — включительно, до конца дня (UTC)
		}
		if !t.After(now) {
			return nil, i18n.Invalid("err.tokens.expires", expires)
		}
		exp = t.UTC().Format(TimeLayout)
	}
	u, err := LoadUser(ctx, r, userID)
	if err != nil {
		return nil, err
	}
	if u.Kind == KindOwner {
		return nil, i18n.Forbidden("err.tokens.owner")
	}
	if u.Disabled {
		return nil, i18n.Conflict("err.tokens.disabled", u.Author)
	}
	prefix, err := randHex(tokenPrefix)
	if err != nil {
		return nil, err
	}
	secret, err := randHex(tokenSecret)
	if err != nil {
		return nil, err
	}
	t := &APIToken{UserID: u.ID, Name: name, Prefix: prefix, CreatedAt: now.UTC().Format(TimeLayout), ExpiresAt: exp}
	err = units.Write(ctx, func(w UserUnit) error {
		// Токен на имя псевдонима обошёл бы объединение.
		if u.Kind == KindAgent {
			a, found, err := w.AgentTx().AgentByID(ctx, u.ID)
			if err != nil {
				return err
			}
			if found && a.AliasOf != 0 {
				return i18n.Conflict("err.agents.alias", u.Author)
			}
		}
		if t.ID, err = w.TokenTx().InsertToken(ctx, *t, hashSecret(secret)); err != nil {
			return err
		}
		return w.Audit(ctx, AuditWho(ctx), fmt.Sprintf("user:%d", u.ID), Ev("au.token_issued", u.Author, name, prefix))
	})
	if err != nil {
		return nil, err
	}
	return &IssuedToken{Token: t, Secret: TokenScheme + prefix + "_" + secret}, nil
}

func RevokeToken(ctx context.Context, units UserUnits, userID, tokenID int64, now time.Time) error {
	return units.Write(ctx, func(w UserUnit) error {
		t, found, err := w.TokenTx().TokenByID(ctx, tokenID)
		if err != nil {
			return err
		}
		if !found || t.UserID != userID || t.RevokedAt != "" {
			return i18n.NotFound("err.nf.token", tokenID)
		}
		if err := w.TokenTx().RevokeToken(ctx, tokenID, now.UTC().Format(TimeLayout)); err != nil {
			return err
		}
		return w.Audit(ctx, AuditWho(ctx), fmt.Sprintf("user:%d", userID), Ev("au.token_revoked", t.Name, t.Prefix))
	})
}

// Неизвестный токен и не тот секрет неотличимы.
func TokenUser(ctx context.Context, units UserUnits, tokens TokenRepo, users UserRepo, raw string, now time.Time) (*User, bool) {
	prefix, secret, ok := parseToken(raw)
	if !ok {
		return nil, false
	}
	t, hash, found, err := tokens.TokenByPrefix(ctx, prefix)
	got := hashSecret(secret)
	if err != nil || !found {
		return nil, false
	}
	if subtle.ConstantTimeCompare([]byte(got), []byte(hash)) != 1 || t.RevokedAt != "" {
		return nil, false
	}
	if t.ExpiresAt != "" {
		if exp, err := time.Parse(TimeLayout, t.ExpiresAt); err != nil || !now.Before(exp) {
			return nil, false
		}
	}
	u, found, err := users.UserByID(ctx, t.UserID)
	if err != nil || !found || u.Disabled || u.Kind == KindOwner {
		return nil, false
	}
	if last, err := time.Parse(TimeLayout, t.LastUsedAt); err != nil || now.Sub(last) >= TokenTouchEvery {
		// Сбой отметки во входе не отказывает: токен проверен.
		_ = units.Write(ctx, func(w UserUnit) error { return w.TokenTx().TouchToken(ctx, t.ID, now.UTC().Format(TimeLayout)) })
	}
	return u, true
}
