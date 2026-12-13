//go:build testkit

package store

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

// Сценарии пользователей и уведомлений для тестов хранилища: прод идёт через service, а тесты пакета не могут
// его импортировать (service зависит от store).

func (s *Store) CreateUser(ctx context.Context, in UserInput) (*User, error) {
	id, err := issue.CreateUser(ctx, s.UserRepo(), in)
	if err != nil {
		return nil, err
	}
	return s.UserByID(ctx, id)
}

func (s *Store) UpdateUser(ctx context.Context, id int64, p UserPatch) (*User, error) {
	if err := issue.UpdateUser(ctx, s.UserRepo(), id, p); err != nil {
		return nil, err
	}
	return s.UserByID(ctx, id)
}

func (s *Store) SetPassword(ctx context.Context, username, pw string) error {
	return issue.SetPassword(ctx, s.UserRepo(), username, pw)
}

func (s *Store) SeedOwnerPassword(ctx context.Context, pw string) (bool, error) {
	return issue.SeedOwnerPassword(ctx, s.UserRepo(), OwnerUser, pw)
}

func (s *Store) SetMember(ctx context.Context, project string, userID int64, role string) error {
	return issue.SetMember(ctx, s.UserRepo(), project, userID, role)
}

func (s *Store) MarkRead(ctx context.Context, who string, ids []int64, all bool) (int, error) {
	return issue.MarkRead(ctx, s.NotifyRepo(), who, ids, all)
}

func (s *Store) Watch(ctx context.Context, taskID int64, who string, on bool) ([]Watcher, error) {
	return issue.Watch(ctx, s.NotifyRepo(), taskID, who, on)
}
