//go:build !prod

package store

import (
	"context"
	"testing"

	"github.com/menkar-dev/doska/internal/issue"
)

// Типы и чтения версий для тестов хранилища: прод читает через service.VersionService.
type (
	Version      = issue.Version
	VersionInput = issue.VersionInput
	ReleaseInput = issue.ReleaseInput
)

// ReleaseResult — итог выпуска с перечитанной версией.
type ReleaseResult struct {
	issue.ReleaseResult
	Version *Version
}

func (s *Store) Version(ctx context.Context, id int64) (*Version, error) {
	v, err := issue.LoadVisibleVersion(ctx, s.VersionRepo(), func(p string) bool { return canSee(ctx, p) }, id)
	if err == nil {
		v.MarkOverdue(s.Today())
	}
	return v, err
}

func (s *Store) Versions(ctx context.Context, project string, released bool) ([]*Version, error) {
	vs, err := issue.ProjectVersions(ctx, s.AdminRepo().Reads(), s.VersionRepo(), func(p string) bool { return canSee(ctx, p) }, project, released)
	for _, v := range vs {
		v.MarkOverdue(s.Today())
	}
	return vs, err
}

func MkVersion(t *testing.T, s *Store, project, name, rel string) *Version {
	t.Helper()
	v, err := s.CreateVersion(context.Background(), project, VersionInput{Name: &name, ReleaseDate: &rel, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func PtrInt(v int) *int { return &v }
