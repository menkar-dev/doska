package service

import (
	"context"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/store"
)

type Via string

const (
	ViaUI   Via = "ui"
	ViaREST Via = "rest"
	ViaMCP  Via = "mcp"
)

type Actor struct {
	Name        string
	Via         Via
	Admin       bool
	Principal   *Principal
	OwnerBearer bool
	Personal    bool
	// Names are the other names a session token holds; empty for a personal token.
	Names []string
}

// An empty author means the token's name and any other is refused; without a personal token it passes as is.
func (a Actor) TokenAuthor(author string) (string, error) {
	name, foreign := a.speaks(author)
	if foreign {
		return "", i18n.Forbidden("err.auth.token_author", strings.TrimSpace(author), a.Name)
	}
	return name, nil
}

// An administrator may name someone else: the principal picks that feed (issue.NotificationRepo.Addressee).
func (a Actor) TokenReader(who string) (string, error) {
	name, foreign := a.speaks(who)
	if foreign && !(a.Principal != nil && a.Principal.Admin) {
		return "", i18n.Forbidden("err.auth.token_feed", strings.TrimSpace(who), a.Name)
	}
	return name, nil
}

// foreign: another name was given
func (a Actor) speaks(name string) (who string, foreign bool) {
	if !a.Personal {
		return name, false
	}
	t := strings.TrimSpace(name)
	if slices.Contains(a.Names, t) {
		return t, false
	}
	return a.Name, t != "" && t != a.Name
}

// Without a sign-in the owner signs as owner.
func UISignature(p *Principal) string {
	if p == nil || p.Owner {
		return store.Owner()
	}
	return p.Name
}

type actorKey struct{}

func WithActor(ctx context.Context, a Actor) context.Context {
	// A personal token may be in an agent's hands, but over REST it signs as the person.
	by := luaapi.ByAgent
	if a.Via == ViaUI || a.Via == ViaREST && issue.PrincipalOf(ctx) != nil && issue.AgentSessionOf(ctx) == 0 {
		by = luaapi.ByPerson
	}
	ctx = issue.WithBy(ctx, by)
	return context.WithValue(ctx, actorKey{}, a)
}

func ActorOf(ctx context.Context) Actor {
	a, _ := ctx.Value(actorKey{}).(Actor)
	return a
}

func (a Actor) CanAnyAuthor() bool { return a.Via == ViaUI && a.Admin }

type AuthorVerdict int

const (
	AuthorOK AuthorVerdict = iota
	AuthorEmpty
	AuthorOwner
	AuthorUser
)

// A token cannot write as owner or as a user, or the journal would lie. A nil isUser skips that check: MCP
// does so, as the transport filters the whole batch. In REST an empty signature is the owner; MCP requires one.
func CheckAuthor(a Actor, author string, isUser func(string) bool) AuthorVerdict {
	t := strings.TrimSpace(author)
	owner := issue.ReservedSignature(t)
	switch a.Via {
	case ViaMCP:
		if t == "" {
			return AuthorEmpty
		}
		if owner {
			return AuthorOwner
		}
		if !a.OwnerBearer && isUser != nil && isUser(t) {
			return AuthorUser
		}
	case ViaREST:
		if a.OwnerBearer {
			return AuthorOK
		}
		switch {
		case t == "":
			return AuthorEmpty
		case owner:
			return AuthorOwner
		case isUser != nil && isUser(t):
			return AuthorUser
		}
	}
	return AuthorOK
}
