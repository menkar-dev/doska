package service

import (
	"context"

	"github.com/menkar-dev/doska/internal/gitserver"
)

// GitServer is one kind of git server. A connector only talks to its server and translates the answer: it knows no
// projects or issues and stores nothing. Errors are those of package gitserver. It never asks for the code.
type GitServer interface {
	About() gitserver.About
	ValidToken(token string) bool
	// ParseRepo takes what a person typed, a path or a link, and returns the path safe to put into an address.
	ParseRepo(input string) (path string, ok bool)
	RepoURL(path string) string
	// PullURL is built from the path and the number, never taken from an answer.
	PullURL(path string, number int) (page, checks string)

	// Check: what the token may read of a repository; with path "" only whether the token itself works.
	Check(ctx context.Context, token, path string) (gitserver.Access, error)
	// Branches reads the commits of at most @most branches whose head differs from known[name]. With an error the
	// branches already read are returned too.
	Branches(ctx context.Context, token, path string, known map[string]string, most int) (gitserver.Branches, error)
	// Pulls returns the pull requests changed last; Pull one by number.
	Pulls(ctx context.Context, token, path string) ([]gitserver.Pull, error)
	Pull(ctx context.Context, token, path string, number int) (gitserver.Pull, error)
	// Tests of a commit. With a MissingError the result holds what could be read.
	Tests(ctx context.Context, token, path, commit string) (gitserver.Tests, error)
}
