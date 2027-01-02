package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

// TaskService reads the links of an issue.
type LinkService struct {
	units issue.LinkUnits
	tasks issue.TaskProjects
	acl   Access
}

func NewLinkService(units issue.LinkUnits, tasks issue.TaskProjects, acl Access) *LinkService {
	return &LinkService{units: units, tasks: tasks, acl: acl}
}

func (s *Service) Links() *LinkService { return s.links }

// The first invisible or read-only issue rejects the whole call.
func (s *LinkService) checkWrite(ctx context.Context, from int64, typ string, to int64) error {
	if from != 0 && to != 0 {
		dependent, other, mutual := issue.LinkDependent(from, typ, to)
		return issue.CheckLink(ctx, s.tasks, s.acl, dependent, other, mutual)
	}
	if id := max(from, to); id != 0 {
		return issue.CheckTask(ctx, s.tasks, s.acl, id, issue.PermEdit)
	}
	return nil
}

// added is false when the link already existed.
func (s *LinkService) Link(ctx context.Context, from int64, in LinkInputDTO) (added bool, err error) {
	ctx = issue.Guarded(ctx)
	if err := s.checkWrite(ctx, from, in.Type, in.To); err != nil {
		return false, err
	}
	return issue.Link(ctx, s.units, from, in.Type, in.To, in.Author)
}

func (s *LinkService) Unlink(ctx context.Context, from int64, in LinkInputDTO) error {
	ctx = issue.Guarded(ctx)
	if err := s.checkWrite(ctx, from, in.Type, in.To); err != nil {
		return err
	}
	return issue.Unlink(ctx, s.units, from, in.Type, in.To, in.Author)
}
