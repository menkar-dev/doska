package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

func (s *Service) CreateSprint(ctx context.Context, in store.SprintInput) (*store.Sprint, error) {
	id, err := issue.CreateSprint(ctx, s.st.SprintRepo(), in)
	if err != nil {
		return nil, err
	}
	return s.st.Sprint(ctx, id)
}

func (s *Service) UpdateSprint(ctx context.Context, id int64, in store.SprintInput) (*store.Sprint, error) {
	if err := issue.UpdateSprint(ctx, s.st.SprintRepo(), id, in); err != nil {
		return nil, err
	}
	return s.st.Sprint(ctx, id)
}

func (s *Service) StartSprint(ctx context.Context, id int64, in store.SprintInput) (*store.Sprint, error) {
	if err := issue.StartSprint(ctx, s.st.SprintRepo(), id, in); err != nil {
		return nil, err
	}
	return s.st.Sprint(ctx, id)
}

func (s *Service) CompleteSprint(ctx context.Context, id int64, in store.CompleteInput) (*store.CompleteResult, error) {
	res, err := issue.CompleteSprint(ctx, s.st.SprintRepo(), id, in)
	if err != nil {
		return nil, err
	}
	if res.Sprint, err = s.st.Sprint(ctx, id); err != nil {
		return nil, err
	}
	return res, nil
}

func (s *Service) DeleteSprint(ctx context.Context, id int64, confirm int, author string) error {
	return issue.DeleteSprint(ctx, s.st.SprintRepo(), id, confirm, author)
}

func (s *Service) Plan(ctx context.Context, sprintID int64, in store.PlanInput) (*store.PlanResult, error) {
	run, err := issue.Plan(ctx, s.st.Planning(), sprintID, in)
	if err != nil {
		return nil, err
	}
	return s.st.PlanReply(ctx, run, in.DryRun)
}

func (s *Service) CreateVersion(ctx context.Context, project string, in store.VersionInput) (*store.Version, error) {
	return s.st.CreateVersion(ctx, project, in)
}

func (s *Service) UpdateVersion(ctx context.Context, id int64, in store.VersionInput) (*store.Version, error) {
	return s.st.UpdateVersion(ctx, id, in)
}

func (s *Service) ReleaseVersion(ctx context.Context, id int64, in store.ReleaseInput) (*store.ReleaseResult, error) {
	return s.st.ReleaseVersion(ctx, id, in)
}

func (s *Service) UnreleaseVersion(ctx context.Context, id int64, author string) (*store.Version, error) {
	return s.st.UnreleaseVersion(ctx, id, author)
}

func (s *Service) DeleteVersion(ctx context.Context, id int64, confirm int, author string) error {
	return s.st.DeleteVersion(ctx, id, confirm, author)
}
