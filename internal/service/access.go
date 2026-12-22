package service

import (
	"context"
	"github.com/menkar-dev/doska/internal/i18n"

	"github.com/menkar-dev/doska/internal/issue"
)

// Access — порт прав читающего: сервисы спрашивают его, а не store.
type Access interface {
	IsAdmin(ctx context.Context) bool
	CanSee(ctx context.Context, project string) bool
	// Scoped — запрос идёт под принципалом или личным токеном: права проверяются по проекту; у общего токена и
	// внутренних вызовов их нет.
	Scoped(ctx context.Context) bool
	// SeesAll — от читающего ничего не скрыто.
	SeesAll(ctx context.Context) bool
	// Writer — чьи права проверяют записи; nil — проверок нет (общий токен, loopback, внутренний вызов).
	Writer(ctx context.Context) *issue.Principal
	// ViaUI — запись пришла из интерфейса: чужие записи задач и стирание истории — только оттуда.
	ViaUI(ctx context.Context) bool
	// CanAnyAuthor — правит и стирает чужие записи (фильтры) только администратор в интерфейсе.
	CanAnyAuthor(ctx context.Context) bool
	// CanAll — право perm в каждом из проектов; пустой список — хотя бы в одном проекте (или администратор).
	CanAll(ctx context.Context, perm string, projects []string) error
}

// principalAccess — права читающего по принципалу из контекста (issue.Principal): его кладёт адаптер аутентификации,
// без него (токен, loopback, внутренний вызов) видно всё.
type principalAccess struct{}

// IsAdmin — администратор по правам пишущего: агент по личному токену им не считается.
func (principalAccess) IsAdmin(ctx context.Context) bool { return issue.WriterOf(ctx).IsAdmin() }

func (principalAccess) CanSee(ctx context.Context, project string) bool {
	return issue.CanSee(ctx, project)
}

func (principalAccess) CanAnyAuthor(ctx context.Context) bool { return ActorOf(ctx).CanAnyAuthor() }

func (principalAccess) Scoped(ctx context.Context) bool { return issue.WriterOf(ctx) != nil }

func (principalAccess) SeesAll(ctx context.Context) bool { return issue.SeesAll(ctx) }

func (principalAccess) Writer(ctx context.Context) *issue.Principal { return issue.WriterOf(ctx) }

func (principalAccess) ViaUI(ctx context.Context) bool { return ActorOf(ctx).Via == ViaUI }

func (principalAccess) CanAll(ctx context.Context, perm string, projects []string) error {
	w := issue.WriterOf(ctx)
	if w.IsAdmin() {
		return nil
	}
	if len(projects) == 0 {
		if w.Rights != nil && w.Rights.Anywhere(perm) {
			return nil
		}
		return i18n.Forbidden("err.forbidden.perm_any", perm)
	}
	// Отказ не называет проект: среди них могут быть невидимые пишущему.
	for _, p := range projects {
		if !w.CanSee(p) || !w.Can(perm, p) {
			return i18n.Forbidden("err.forbidden.perm_all", perm)
		}
	}
	return nil
}
