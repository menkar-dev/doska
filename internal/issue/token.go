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

// Личные API-токены. Токен — «dsk_<prefix>_<secret>»: prefix ищет строку, secret — 32 случайных байта, хранится
// только его SHA-256 и сравнивается за постоянное время. Сам токен показывается один раз при выдаче.

const (
	TokenScheme  = "dsk_"
	tokenPrefix  = 6  // байт префикса (12 hex)
	tokenSecret  = 32 // байт секрета (64 hex)
	maxTokenName = 64
	// TokenTouchEvery — last_used_at пишется не чаще: иначе каждый запрос агента стал бы записью в базу.
	TokenTouchEvery = time.Minute
)

// APIToken — личный токен без секрета и хэша.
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

// IssuedToken — выданный токен; Secret — весь токен целиком, существует только в ответе на выдачу.
type IssuedToken struct {
	Token  *APIToken
	Secret string
}

// LegacyUse — запросы по общему токену под одним автором.
type LegacyUse struct {
	Author    string
	Requests  int64
	FirstSeen string
	LastSeen  string
}

// LooksLikePersonalToken — строка в форме личного токена: общий токен так не проверяется.
func LooksLikePersonalToken(v string) bool { return strings.HasPrefix(v, TokenScheme) }

// parseToken разбирает «dsk_<prefix>_<secret>».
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

// hashSecret — SHA-256 секрета в hex: секрет случайный и длинный, соль и медленный хэш ему не нужны.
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

// IssueToken выдаёт токен пользователю. Владельцу токен не выдаётся: от его имени пишет только интерфейс.
// expires — пусто или время в TimeLayout/DateLayout; в прошлом — отказ.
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
			t = t.Add(24 * time.Hour) // дата — включительно: токен живёт до конца дня (UTC)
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
		// Псевдоним не пишет сам: токен на его имя обошёл бы объединение.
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

// RevokeToken отзывает токен пользователя; чужой или уже отозванный номер — NotFound.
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

// TokenUser — пользователь живого личного токена: не отозван, не истёк, пользователь не отключён. Неизвестный и
// не тот секрет неотличимы для вызывающего. Последнее использование пишется не чаще TokenTouchEvery.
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
		// Сбой отметки не отказывает во входе: токен проверен.
		_ = units.Write(ctx, func(w UserUnit) error { return w.TokenTx().TouchToken(ctx, t.ID, now.UTC().Format(TimeLayout)) })
	}
	return u, true
}
