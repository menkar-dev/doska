//go:build testkit

package store

import (
	"context"
	"testing"
)

func MkSprint(t *testing.T, s *Store, project, name string, capacity int) *Sprint {
	t.Helper()
	sp, err := s.CreateSprint(context.Background(), SprintInput{Name: &name, Capacity: &capacity, Author: "test"})
	if err != nil {
		t.Fatal(err)
	}
	return sp
}

func ErrOnly(_ any, err error) error { return err }
