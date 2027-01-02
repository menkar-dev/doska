package service

import (
	"context"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

type GitService struct {
	repo  issue.GitReads
	proj  issue.ProjectReader
	units issue.AdminRepo
	acl   Access
	now   func() time.Time
	users issue.UserRepo
	hub   *gitHub
}

func NewGitService(repo issue.GitReads, proj issue.ProjectReader, units issue.AdminRepo, users issue.UserRepo, acl Access, now func() time.Time) *GitService {
	return &GitService{repo: repo, proj: proj, units: units, users: users, acl: acl, now: now, hub: newGitHub("")}
}

func (s *Service) Git() *GitService { return s.git }

// Only a project administrator manages its repositories; a hidden project reads as missing.
func (s *GitService) Require(ctx context.Context, project string) error {
	_, found, err := s.proj.ProjectState(ctx, project)
	if err != nil {
		return err
	}
	if !found || !s.acl.CanSee(ctx, project) {
		return i18n.NotFound("err.nf.project", project)
	}
	return s.acl.Writer(ctx).Require(issue.PermAdminister, project)
}

// This answer is the only place the token is ever shown.
func (s *GitService) Connect(ctx context.Context, project, author string) (*GitTokenDTO, error) {
	if err := s.Require(ctx, project); err != nil {
		return nil, err
	}
	r, token, err := issue.ConnectGitRepo(ctx, s.units, project, author)
	if err != nil {
		return nil, err
	}
	return &GitTokenDTO{ID: r.ID, Token: token}, nil
}

func (s *GitService) Remove(ctx context.Context, project string, id int64, author string) error {
	if err := s.Require(ctx, project); err != nil {
		return err
	}
	return issue.RemoveGitRepo(ctx, s.units, project, id, author)
}

// The hook sends its own token and no principal: the token is the whole right.
func (s *GitService) Report(ctx context.Context, token string, in issue.GitReport) error {
	r, err := issue.AuthenticateGit(ctx, s.repo, token)
	if err != nil {
		return err
	}
	return issue.ApplyGitReport(ctx, s.units, r.ID, in)
}

// Authenticate refuses a wrong token before the body is read.
func (s *GitService) Authenticate(ctx context.Context, token string) error {
	_, err := issue.AuthenticateGit(ctx, s.repo, token)
	return err
}

func (s *GitService) Connected(ctx context.Context, project string) (bool, error) {
	if project == "" || !s.acl.CanSee(ctx, project) {
		return false, nil
	}
	return s.repo.GitConnected(ctx, project)
}
