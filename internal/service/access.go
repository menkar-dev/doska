package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/store"
)

// Access — порт прав читающего: сервисы спрашивают его, а не store.
type Access interface {
	IsAdmin(ctx context.Context) bool
	CanSee(ctx context.Context, project string) bool
	// CanAnyAuthor — правит и стирает чужие записи (фильтры) только администратор в интерфейсе.
	CanAnyAuthor(ctx context.Context) bool
}

// storeAccess — адаптер над правами из контекста; уйдёт вместе с переводом домена пользователей.
type storeAccess struct{}

func (storeAccess) IsAdmin(ctx context.Context) bool { return store.IsAdmin(ctx) }

func (storeAccess) CanSee(ctx context.Context, project string) bool {
	return store.CanSee(ctx, project)
}

func (storeAccess) CanAnyAuthor(ctx context.Context) bool { return ActorOf(ctx).CanAnyAuthor() }
