// Package gitserver holds what the board and a connector to a git server say to each other: plain values and a few
// kinds of errors. It imports nothing of the board, so that a connector can live outside it.
package gitserver

import (
	"errors"
	"time"
)

// The things a token may be allowed to read. A connector names each in the words of its server.
const (
	PermBranches = "branches"
	PermPulls    = "pulls"
	PermRuns     = "runs"     // results of the server's own pipelines
	PermStatuses = "statuses" // results reported by other services
)

// About describes a server.
type About struct {
	ID          string // stored in the database: lower case, never renamed
	Name        string
	Permissions []Permission
	NewTokenURL string // the form for a new token, the permissions already chosen when the server can
	TokensURL   string // the list of tokens
}

type Permission struct{ ID, Name string }

// Access is what a token turned out to be allowed to do.
type Access struct {
	Missing []string  // Perm… values
	Expires time.Time // zero: unknown or never
}

// Branches is the answer about the branches of a repository. The main branch is not among them.
type Branches struct {
	// Complete: Items name every branch, so one that is absent is gone.
	Complete bool
	Items    []Branch
}

type Branch struct {
	Name string
	Head string // the commit id
	// Read: Total and Commits were read this time. A branch whose head the board already knows is not read, and one
	// over the limit of a call is left for the next.
	Read bool
	// Total is how many commits the branch has that the main branch has not.
	Total int
	// Commits are the newest of them, newest first; fewer than Total for a long branch.
	Commits []Commit
}

type Commit struct {
	SHA     string
	Message string
	Author  string
	At      string // RFC 3339
}

// PullState is open, merged or closed.
const (
	Open   = "open"
	Merged = "merged"
	Closed = "closed"
)

type Pull struct {
	Number int
	Title  string
	State  string
	Head   string // the commit the tests run on
	Branch string // empty when the branch is not one of the repository itself
	// Trusted: a branch of the repository itself, or a fork of one of its people. The board links no other: anyone may
	// open a pull request from a fork and name any issue in it.
	Trusted bool
}

// Tests is "", "passed", "failed" or "running".
type Tests string

const (
	Passed  Tests = "passed"
	Failed  Tests = "failed"
	Running Tests = "running"
)

var (
	// ErrToken: the server does not accept the token.
	ErrToken = errors.New("token")
	// ErrNotFound: there is no such thing, or the token does not see it; servers do not tell which.
	ErrNotFound = errors.New("missing")
	// ErrNetwork: no usable answer.
	ErrNetwork = errors.New("net")
)

// MissingError: the token lacks a permission.
type MissingError struct{ Permission string }

func (e MissingError) Error() string { return "missing permission " + e.Permission }

// LimitError: ask nothing with this token until then. A result returned along with it is usable.
type LimitError struct{ Until time.Time }

func (LimitError) Error() string { return "limit" }
