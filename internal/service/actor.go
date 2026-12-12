package service

import (
	"context"
	"strings"

	"github.com/menkar-dev/doska/internal/store"
)

// Via — каналом какого адаптера пришла запись.
type Via string

const (
	ViaUI   Via = "ui"   // cookie интерфейса или сервис без токена
	ViaREST Via = "rest" // токен на /api
	ViaMCP  Via = "mcp"  // токен на /mcp
)

// Actor — кто пишет. Адаптеры выводят его из сессии и заголовков и кладут в контекст;
// правила авторства и прав читают только его.
type Actor struct {
	Name      string
	Via       Via
	Admin     bool
	Principal *store.Principal
	// OwnerBearer — TASKBOARD_OWNER_BEARER: токен REST/MCP вправе подписываться пользователем.
	OwnerBearer bool
}

type actorKey struct{}

func WithActor(ctx context.Context, a Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, a)
}

// ActorOf — актёр из контекста; без него (внутренний вызов) — нулевой, без особых прав.
func ActorOf(ctx context.Context) Actor {
	a, _ := ctx.Value(actorKey{}).(Actor)
	return a
}

// CanAnyAuthor — правит и стирает чужие записи только администратор в интерфейсе.
func (a Actor) CanAnyAuthor() bool { return a.Via == ViaUI && a.Admin }

// AuthorVerdict — итог проверки подписи записи.
type AuthorVerdict int

const (
	AuthorOK    AuthorVerdict = iota
	AuthorEmpty               // подписи нет, а канал её требует
	AuthorOwner               // подпись владельца: от его имени пишет только интерфейс
	AuthorUser                // подпись именем учётной записи
)

// CheckAuthor — единое правило подписи: по токену нельзя писать от имени владельца или
// пользователя, иначе журнал врал бы, кто что решил. isUser — «имя занято учётной записью»;
// nil — не проверять (так зовёт инструмент MCP: имена пользователей отсекает транспорт, целиком
// по батчу). У REST пустая подпись и есть владелец; у MCP автор обязателен и при OwnerBearer.
func CheckAuthor(a Actor, author string, isUser func(string) bool) AuthorVerdict {
	t := strings.TrimSpace(author)
	owner := store.NormAssignee(t) == store.Owner
	switch a.Via {
	case ViaMCP:
		if t == "" {
			return AuthorEmpty
		}
		if owner {
			return AuthorOwner
		}
		if !a.OwnerBearer && isUser != nil && store.NormUsername(t) != store.OwnerUser && isUser(t) {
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
