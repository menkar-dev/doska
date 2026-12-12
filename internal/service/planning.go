package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/store"
)

// CreateSprint заводит спринт.
func (s *Service) CreateSprint(ctx context.Context, in store.SprintInput) (*store.Sprint, error) {
	return s.st.CreateSprint(ctx, in)
}

// UpdateSprint правит спринт.
func (s *Service) UpdateSprint(ctx context.Context, id int64, in store.SprintInput) (*store.Sprint, error) {
	return s.st.UpdateSprint(ctx, id, in)
}

// StartSprint запускает спринт.
func (s *Service) StartSprint(ctx context.Context, id int64, in store.SprintInput) (*store.Sprint, error) {
	return s.st.StartSprint(ctx, id, in)
}

// CompleteSprint закрывает спринт.
func (s *Service) CompleteSprint(ctx context.Context, id int64, in store.CompleteInput) (*store.CompleteResult, error) {
	return s.st.CompleteSprint(ctx, id, in)
}

// DeleteSprint удаляет спринт.
func (s *Service) DeleteSprint(ctx context.Context, id int64, confirm int, author string) error {
	return s.st.DeleteSprint(ctx, id, confirm, author)
}

// Plan меняет состав спринта.
func (s *Service) Plan(ctx context.Context, sprintID int64, in store.PlanInput) (*store.PlanResult, error) {
	return s.st.Plan(ctx, sprintID, in)
}

// CreateVersion заводит релиз.
func (s *Service) CreateVersion(ctx context.Context, project string, in store.VersionInput) (*store.Version, error) {
	return s.st.CreateVersion(ctx, project, in)
}

// UpdateVersion правит релиз.
func (s *Service) UpdateVersion(ctx context.Context, id int64, in store.VersionInput) (*store.Version, error) {
	return s.st.UpdateVersion(ctx, id, in)
}

// ReleaseVersion выпускает релиз.
func (s *Service) ReleaseVersion(ctx context.Context, id int64, in store.ReleaseInput) (*store.ReleaseResult, error) {
	return s.st.ReleaseVersion(ctx, id, in)
}

// UnreleaseVersion возвращает релиз в работу.
func (s *Service) UnreleaseVersion(ctx context.Context, id int64, author string) (*store.Version, error) {
	return s.st.UnreleaseVersion(ctx, id, author)
}

// DeleteVersion удаляет релиз.
func (s *Service) DeleteVersion(ctx context.Context, id int64, confirm int, author string) error {
	return s.st.DeleteVersion(ctx, id, confirm, author)
}
