package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// Настройки доски: сценарии — в internal/issue, здесь они гонятся над хранилищем и после записи читается
// то, что увидит вызывающий.

func (s *Service) CreateUser(ctx context.Context, in store.UserInput) (*store.User, error) {
	id, err := issue.CreateUser(ctx, s.st.UserRepo(), in)
	if err != nil {
		return nil, err
	}
	return s.st.UserByID(ctx, id)
}

func (s *Service) UpdateUser(ctx context.Context, id int64, p store.UserPatch) (*store.User, error) {
	if err := issue.UpdateUser(ctx, s.st.UserRepo(), id, p); err != nil {
		return nil, err
	}
	return s.st.UserByID(ctx, id)
}

func (s *Service) SetPassword(ctx context.Context, username, pw string) error {
	return issue.SetPassword(ctx, s.st.UserRepo(), username, pw)
}

// SeedOwnerPassword задаёт пароль owner из окружения один раз: если пароль уже есть, не трогает.
func (s *Service) SeedOwnerPassword(ctx context.Context, pw string) (bool, error) {
	return issue.SeedOwnerPassword(ctx, s.st.UserRepo(), store.OwnerUser, pw)
}

func (s *Service) SetMember(ctx context.Context, project string, userID int64, role string) error {
	return issue.SetMember(ctx, s.st.UserRepo(), project, userID, role)
}

// Users — все пользователи; видит только администратор.
func (s *Service) Users(ctx context.Context) ([]*store.User, error) {
	if err := store.RequireAdmin(ctx); err != nil {
		return nil, err
	}
	return s.st.Users(ctx)
}

// Members — участники проекта; видит только администратор.
func (s *Service) Members(ctx context.Context, project string) ([]*store.Member, error) {
	if err := store.RequireAdmin(ctx); err != nil {
		return nil, err
	}
	return s.st.Members(ctx, project)
}

// Audit — журнал настроек; читает только администратор.
func (s *Service) Audit(ctx context.Context, limit int) ([]store.AuditEntry, error) {
	if err := store.RequireAdmin(ctx); err != nil {
		return nil, err
	}
	return s.st.Audit(ctx, limit)
}

// AuditPage — страница журнала настроек по id; читает только администратор.
func (s *Service) AuditPage(ctx context.Context, after int64, asc bool, limit int, total *int) ([]store.AuditEntry, bool, error) {
	if err := store.RequireAdmin(ctx); err != nil {
		return nil, false, err
	}
	return s.st.AuditPage(ctx, after, asc, limit, total)
}
