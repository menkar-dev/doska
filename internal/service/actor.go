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
	// the other names a session token holds; empty for a personal token
	Names []string
}

// пустой author — имя токена, другой — отказ; без личного токена как есть
func (a Actor) TokenAuthor(author string) (string, error) {
	name, foreign := a.speaks(author)
	if foreign {
		return "", i18n.Forbidden("err.auth.token_author", strings.TrimSpace(author), a.Name)
	}
	return name, nil
}

// Администратору чужое имя не отказ: его ленту выбирает принципал (issue.NotificationRepo.Addressee).
func (a Actor) TokenReader(who string) (string, error) {
	name, foreign := a.speaks(who)
	if foreign && !(a.Principal != nil && a.Principal.Admin) {
		return "", i18n.Forbidden("err.auth.token_feed", strings.TrimSpace(who), a.Name)
	}
	return name, nil
}

// foreign — названо другое имя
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

// у owner и без входа — подпись owner
func UISignature(p *Principal) string {
	if p == nil || p.Owner {
		return store.Owner()
	}
	return p.Name
}

type actorKey struct{}

func WithActor(ctx context.Context, a Actor) context.Context {
	// a person's own token may be in the hands of an agent, but over REST it signs as the person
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
	AuthorOK    AuthorVerdict = iota
	AuthorEmpty               // подписи нет, а канал её требует
	AuthorOwner               // от имени owner пишет только интерфейс
	AuthorUser
)

// По токену нельзя писать от имени owner или пользователя, иначе журнал врал бы. isUser nil — не проверять: так зовёт MCP, имена отсекает транспорт по всему батчу. У REST пустая подпись и есть owner; у MCP автор обязателен и при OwnerBearer.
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
