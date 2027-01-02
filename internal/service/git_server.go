package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/gitserver"
)

// GitServer connects one kind of git server. It knows no projects or issues, stores nothing and never asks for
// the code. Errors are those of package gitserver.
type GitServer interface {
	About() gitserver.About
	ValidToken(token string) bool
	// ParseRepo takes a typed path or link and returns a path that is safe to put into an address.
	ParseRepo(input string) (path string, ok bool)
	RepoURL(path string) string
	// PullURL is built from the path and the number, never taken from an answer.
	PullURL(path string, number int) (page, checks string)

	// With path "" Check only tells whether the token works.
	Check(ctx context.Context, token, path string) (gitserver.Access, error)
	// Reads at most most branches whose head differs from known[name]; an error comes with those already read.
	Branches(ctx context.Context, token, path string, known map[string]string, most int) (gitserver.Branches, error)
	// Pulls returns the pull requests changed last.
	Pulls(ctx context.Context, token, path string) ([]gitserver.Pull, error)
	Pull(ctx context.Context, token, path string, number int) (gitserver.Pull, error)
	// With a MissingError the result holds what could be read.
	Tests(ctx context.Context, token, path, commit string) (gitserver.Tests, error)
}
