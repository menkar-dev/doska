package issue

import (
	"context"
	"crypto/subtle"
	"fmt"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// A session token "dsa_<prefix>_<secret>" is issued for the issuing secret. It acts only under the names
// leased to it (agent_profiles.lease_session). Use keeps only the first name; one claimed later lives like any
// lease, by writes under it, or one-off agents of a long-lived token would fill the pool.

const (
	AgentTokenScheme = "dsa_"
	// renewal by use never goes past this
	AgentSessionMax = 24 * time.Hour

	agentSessionRenewEvery = time.Minute
	agentSessionKeep       = 30 * 24 * time.Hour
)

type AgentSession struct {
	ID     int64
	UserID int64 // the name the token was issued with
	Prefix string
	// fingerprint of the issuing secret: a changed secret kills the token
	SecretGen    string
	CreatedAt    string
	ExpiresAt    string
	MaxExpiresAt string
	RevokedAt    string
	// not 0 — a launch token: it lives and dies with that run
	Run int64
}

type IssuedAgentSession struct {
	Token   string
	Name    string
	Role    string
	Card    string
	Expires string
}

type AgentSessionAuth struct {
	ID         int64
	Expires    string
	MaxExpires string
	Primary    *User
	// every name the token may sign with, the primary one included
	Names []*User
	// a launch token acts in this project only
	Launch  bool
	Project string
}

// SessionRef marks a context as acting through a session token.
type SessionRef struct {
	ID int64
}

type sessionRefKey struct{}

func WithAgentSession(ctx context.Context, id int64) context.Context {
	return context.WithValue(ctx, sessionRefKey{}, SessionRef{ID: id})
}

// 0 — not a session token.
func AgentSessionOf(ctx context.Context) int64 {
	r, _ := ctx.Value(sessionRefKey{}).(SessionRef)
	return r.ID
}

// The name is claimed with the token; neither an administrator agent nor a person is ever given out.
func IssueAgentSession(ctx context.Context, units UserUnits, now time.Time, gen, role, card, name string, ttl time.Duration) (*IssuedAgentSession, error) {
	role, name, card, err := claimArgs(role, card, name)
	if err != nil {
		return nil, err
	}
	prefix, err := randHex(tokenPrefix)
	if err != nil {
		return nil, err
	}
	secret, err := randHex(tokenSecret)
	if err != nil {
		return nil, err
	}
	stamp := now.UTC().Format(TimeLayout)
	expires := now.Add(min(ttl, AgentSessionMax)).UTC().Format(TimeLayout)
	var out *IssuedAgentSession
	err = units.Write(ctx, func(u UserUnit) error {
		at := u.AgentTx()
		a, lease, _, err := claimName(ctx, u, now, role, card, name, expires, 0, true)
		if err != nil {
			return err
		}
		if a == nil {
			return i18n.Conflict("err.agents.none_free", role)
		}
		if err := at.PruneAgentSessions(ctx, now.Add(-agentSessionKeep).UTC().Format(TimeLayout)); err != nil {
			return err
		}
		id, err := at.InsertAgentSession(ctx, AgentSession{UserID: a.ID, Prefix: prefix, SecretGen: gen, CreatedAt: stamp,
			ExpiresAt: expires, MaxExpiresAt: now.Add(AgentSessionMax).UTC().Format(TimeLayout)}, hashSecret(secret))
		if err != nil {
			return err
		}
		bound, err := at.BindLease(ctx, a.ID, id, stamp, expires)
		if err != nil {
			return err
		}
		if !bound {
			return i18n.Conflict("err.agents.none_free", role)
		}
		out = &IssuedAgentSession{Token: AgentTokenScheme + prefix + "_" + secret, Name: a.Name, Role: lease.Role,
			Card: lease.Card, Expires: expires}
		return u.Audit(ctx, AuditWho(ctx), fmt.Sprintf("user:%d", a.ID), Ev("au.agent_token_issued", a.Name, role, prefix))
	})
	return out, err
}

// Unknown, revoked, expired, issued under another secret and a lost name all look alike. Use renews the token.
func AuthenticateAgentSession(ctx context.Context, units UserUnits, agents AgentRepo, users UserRepo, raw, gen string, ttl time.Duration, now time.Time) (*AgentSessionAuth, bool) {
	prefix, secret, ok := splitToken(AgentTokenScheme, raw)
	if !ok || gen == "" {
		return nil, false
	}
	s, hash, found, err := agents.AgentSessionByPrefix(ctx, prefix)
	got := hashSecret(secret)
	if err != nil || !found {
		return nil, false
	}
	if subtle.ConstantTimeCompare([]byte(got), []byte(hash)) != 1 || s.RevokedAt != "" ||
		subtle.ConstantTimeCompare([]byte(s.SecretGen), []byte(gen)) != 1 {
		return nil, false
	}
	stamp := now.UTC().Format(TimeLayout)
	if s.ExpiresAt <= stamp || s.MaxExpiresAt <= stamp {
		return nil, false
	}
	if s.Run != 0 {
		return authenticateLaunch(ctx, agents, users, s, stamp)
	}
	held, err := agents.SessionAgents(ctx, s.ID, stamp)
	if err != nil {
		return nil, false
	}
	out := &AgentSessionAuth{ID: s.ID, Expires: s.ExpiresAt, MaxExpires: s.MaxExpiresAt}
	for _, a := range held {
		if a.Admin || a.Disabled || a.AliasOf != 0 {
			continue
		}
		u, found, err := users.UserByID(ctx, a.ID)
		if err != nil || !found || u.Disabled || u.Kind != KindAgent || u.IsAdmin() {
			continue
		}
		out.Names = append(out.Names, u)
		if a.ID == s.UserID {
			out.Primary = u
		}
	}
	if out.Primary == nil {
		return nil, false
	}
	until := now.Add(min(ttl, AgentSessionMax)).UTC().Format(TimeLayout)
	until = min(until, s.MaxExpiresAt)
	if renewAt, err := time.Parse(TimeLayout, s.ExpiresAt); err == nil &&
		until > renewAt.Add(agentSessionRenewEvery).UTC().Format(TimeLayout) {
		// a failed renewal does not refuse a valid token
		if units.Write(ctx, func(u UserUnit) error {
			if err := u.AgentTx().RenewAgentSession(ctx, s.ID, until); err != nil {
				return err
			}
			return u.AgentTx().ExtendSessionLease(ctx, s.ID, s.UserID, stamp, until)
		}) == nil {
			out.Expires = until
		}
	}
	return out, true
}

// Revoking also returns every name the token holds.
func RevokeAgentSession(ctx context.Context, units UserUnits, agents AgentRepo, id int64, now time.Time) error {
	s, found, err := agents.AgentSessionByID(ctx, id)
	if err != nil {
		return err
	}
	if !found || s.RevokedAt != "" {
		return i18n.NotFound("err.nf.token", id)
	}
	return units.Write(ctx, func(u UserUnit) error {
		at := u.AgentTx()
		if err := at.RevokeAgentSession(ctx, id, now.UTC().Format(TimeLayout)); err != nil {
			return err
		}
		a, found, err := at.AgentByID(ctx, s.UserID)
		if err != nil || !found {
			return err
		}
		return u.Audit(ctx, AuditWho(ctx), fmt.Sprintf("user:%d", a.ID), Ev("au.agent_token_revoked", a.Name, s.Prefix))
	})
}

// keepGen "" revokes every live session.
func RevokeAgentSessions(ctx context.Context, units UserUnits, keepGen string, now time.Time) error {
	return units.Write(ctx, func(u UserUnit) error {
		n, err := u.AgentTx().RevokeAgentSessionsExcept(ctx, keepGen, now.UTC().Format(TimeLayout))
		if err != nil || n == 0 {
			return err
		}
		return u.Audit(ctx, AuditWho(ctx), "agents", Ev("au.agent_tokens_dropped", n))
	})
}

func claimArgs(role, card, name string) (string, string, string, error) {
	role, name, card = strings.ToLower(strings.TrimSpace(role)), strings.TrimSpace(name), strings.TrimSpace(card)
	if !agentRoleRE.MatchString(role) {
		return "", "", "", i18n.Invalid("err.agents.role")
	}
	if len(card) > maxLeaseCard {
		return "", "", "", i18n.Invalid("err.agents.card")
	}
	return role, name, card, nil
}
