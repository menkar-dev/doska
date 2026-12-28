package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

const (
	AgentTokenScheme = issue.AgentTokenScheme
	AgentSessionMax  = issue.AgentSessionMax
)

// The secret is shown only here.
type IssuedAgentTokenDTO struct {
	Token   string `json:"token"`
	Name    string `json:"name"`
	Role    string `json:"role"`
	Card    string `json:"card,omitempty"`
	Expires string `json:"expires_at"`
}

type AgentTokenInputDTO struct {
	Role string `json:"role"`
	Card string `json:"card,omitempty"`
	Name string `json:"name,omitempty"`
}

type AgentTokenSelfDTO struct {
	Name    string   `json:"name"`
	Names   []string `json:"names"`
	Expires string   `json:"expires_at"`
	// use does not renew the token past this
	MaxExpires string `json:"max_expires_at"`
}

// What a valid session token may act as.
type AgentSession struct {
	ID         int64
	Expires    string
	MaxExpires string
	Primary    *UserDTO
	Names      []*UserDTO
	// a launch token: MCP only, one project
	Launch  bool
	Project string
}

// nil — the token holds no such name.
func (s *AgentSession) Named(name string) *UserDTO {
	for _, u := range s.Names {
		if u.Author == name {
			return u
		}
	}
	return nil
}

func (s *AgentSession) Self() *AgentTokenSelfDTO {
	out := &AgentTokenSelfDTO{Name: s.Primary.Author, Expires: s.Expires, MaxExpires: s.MaxExpires}
	for _, u := range s.Names {
		out.Names = append(out.Names, u.Author)
	}
	return out
}

// SecretGen is what a session remembers of the issuing secret; "" when issuing is off.
func SecretGen(secret string) string {
	if secret == "" {
		return ""
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte("doska agent session tokens v1"))
	return hex.EncodeToString(m.Sum(nil))
}

// The caller has already checked the issuing secret.
func (s *AgentService) IssueSession(ctx context.Context, gen string, in AgentTokenInputDTO, ttl time.Duration) (*IssuedAgentTokenDTO, error) {
	t, err := issue.IssueAgentSession(ctx, s.units, s.now(), gen, in.Role, in.Card, in.Name, ttl)
	if err != nil {
		return nil, err
	}
	return &IssuedAgentTokenDTO{Token: t.Token, Name: t.Name, Role: t.Role, Card: t.Card, Expires: t.Expires}, nil
}

func (s *AgentService) AuthenticateSession(ctx context.Context, raw, gen string, ttl time.Duration) (*AgentSession, bool) {
	a, ok := issue.AuthenticateAgentSession(ctx, s.units, s.repo, s.users, raw, gen, ttl, s.now())
	if !ok {
		return nil, false
	}
	out := &AgentSession{ID: a.ID, Expires: a.Expires, MaxExpires: a.MaxExpires, Primary: userDTO(a.Primary),
		Launch: a.Launch, Project: a.Project}
	for _, u := range a.Names {
		out.Names = append(out.Names, userDTO(u))
	}
	return out, true
}

// Only the token's own session: the context carries it.
func (s *AgentService) RevokeOwnSession(ctx context.Context) error {
	id := issue.AgentSessionOf(ctx)
	if id == 0 {
		return i18n.Forbidden("err.agents.session_only")
	}
	return issue.RevokeAgentSession(ctx, s.units, s.repo, id, s.now())
}

// Drops the tokens issued under any other secret; "" drops all of them.
func (s *AgentService) RevokeSessions(ctx context.Context, keepGen string) error {
	return issue.RevokeAgentSessions(ctx, s.units, keepGen, s.now())
}

// A session returns only the names it took itself, never the one its token stands on.
func (s *AgentService) sessionMayRelease(ctx context.Context, name string) error {
	id := issue.AgentSessionOf(ctx)
	if id == 0 {
		return nil
	}
	ses, found, err := s.repo.AgentSessionByID(ctx, id)
	if err != nil {
		return err
	}
	held, err := s.repo.SessionAgents(ctx, id, s.now().UTC().Format(issue.TimeLayout))
	if err != nil {
		return err
	}
	for _, a := range held {
		if found && a.Name == name && a.ID != ses.UserID {
			return nil
		}
	}
	return i18n.Forbidden("err.agents.session_release", name)
}
