//go:build testkit

package store

import (
	"context"
	"testing"
)

func MkVersion(t *testing.T, s *Store, project, name, rel string) *Version {
	t.Helper()
	v, err := s.CreateVersion(context.Background(), project, VersionInput{Name: &name, ReleaseDate: &rel, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func PtrInt(v int) *int { return &v }
