package service

import (
	"context"
	"github.com/menkar-dev/doska/internal/i18n"

	"github.com/menkar-dev/doska/internal/issue"
)

type Access interface {
	IsAdmin(ctx context.Context) bool
	CanSee(ctx context.Context, project string) bool
	// У общего токена и внутренних вызовов проверок по проекту нет.
	Scoped(ctx context.Context) bool
	SeesAll(ctx context.Context) bool
	// nil — проверок нет (общий токен, loopback, внутренний вызов).
	Writer(ctx context.Context) *issue.Principal
	// чужие записи задач и стирание истории — только из интерфейса
	ViaUI(ctx context.Context) bool
	CanAnyAuthor(ctx context.Context) bool
	// пустой список — хотя бы в одном проекте (или администратор)
	CanAll(ctx context.Context, perm string, projects []string) error
}

type principalAccess struct{}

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
	// среди проектов могут быть невидимые пишущему
	for _, p := range projects {
		if !w.CanSee(p) || !w.Can(perm, p) {
			return i18n.Forbidden("err.forbidden.perm_all", perm)
		}
	}
	return nil
}
