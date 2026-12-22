package service

import (
	"context"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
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
	Principal *Principal
	// OwnerBearer — TASKBOARD_OWNER_BEARER: токен REST/MCP вправе подписываться пользователем.
	OwnerBearer bool
	// Personal — запрос пришёл с личным токеном: подпись записи — Name, а не author из запроса.
	Personal bool
}

// TokenAuthor — подпись записи по личному токену: пустой author — имя токена, то же — оно же, другой — отказ.
// Без личного токена author возвращается как есть.
func (a Actor) TokenAuthor(author string) (string, error) {
	name, foreign := a.speaks(author)
	if foreign {
		return "", i18n.Forbidden("err.auth.token_author", strings.TrimSpace(author), a.Name)
	}
	return name, nil
}

// TokenReader — чью ленту уведомлений читает запрос: по личному токену то же правило, что у подписи. Администратору
// чужое имя не отказ: его ленту выбирает принципал (issue.NotificationRepo.Addressee).
func (a Actor) TokenReader(who string) (string, error) {
	name, foreign := a.speaks(who)
	if foreign && !(a.Principal != nil && a.Principal.Admin) {
		return "", i18n.Forbidden("err.auth.token_feed", strings.TrimSpace(who), a.Name)
	}
	return name, nil
}

// speaks — от чьего имени запрос: по личному токену — имя токена; foreign — названо другое. Без личного токена имя
// остаётся как есть.
func (a Actor) speaks(name string) (who string, foreign bool) {
	if !a.Personal {
		return name, false
	}
	t := strings.TrimSpace(name)
	return a.Name, t != "" && t != a.Name
}

// UISignature — подпись записи из интерфейса: имя вошедшего; у владельца и без входа — подпись владельца.
func UISignature(p *Principal) string {
	if p == nil || p.Owner {
		return store.Owner()
	}
	return p.Name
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
	owner := store.NormAssignee(t) == store.Owner()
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
