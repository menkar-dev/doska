package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

// Access — порт прав читающего: сервисы спрашивают его, а не store.
type Access interface {
	IsAdmin(ctx context.Context) bool
	CanSee(ctx context.Context, project string) bool
	// Scoped — запрос идёт под принципалом: права проверяются по проекту; у токена и внутренних вызовов их нет.
	Scoped(ctx context.Context) bool
	CanWrite(ctx context.Context, project string) bool
	// CanAnyAuthor — правит и стирает чужие записи (фильтры) только администратор в интерфейсе.
	CanAnyAuthor(ctx context.Context) bool
}

// principalAccess — права читающего по принципалу из контекста (issue.Principal): его кладёт адаптер аутентификации,
// без него (токен, loopback, внутренний вызов) видно всё.
type principalAccess struct{}

func (principalAccess) IsAdmin(ctx context.Context) bool { return issue.IsAdmin(ctx) }

func (principalAccess) CanSee(ctx context.Context, project string) bool {
	return issue.CanSee(ctx, project)
}

func (principalAccess) CanAnyAuthor(ctx context.Context) bool { return ActorOf(ctx).CanAnyAuthor() }

func (principalAccess) Scoped(ctx context.Context) bool { return issue.PrincipalOf(ctx) != nil }

func (principalAccess) CanWrite(ctx context.Context, project string) bool {
	return issue.PrincipalOf(ctx).CanWrite(project)
}
