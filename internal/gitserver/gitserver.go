// Package gitserver holds the plain values and errors shared by the board and a git server connector.
// It imports nothing of the board, so a connector can live outside it.
package gitserver

import (
	"errors"
	"time"
)

// What a token may be allowed to read; a connector names each in its server's words.
const (
	PermBranches = "branches"
	PermPulls    = "pulls"
	PermRuns     = "runs"     // results of the server's own pipelines
	PermStatuses = "statuses" // results reported by other services
)

type About struct {
	ID          string // stored in the database: lower case, never renamed
	Name        string
	Permissions []Permission
	NewTokenURL string // form for a new token, with permissions preselected when the server can
	TokensURL   string // the list of tokens
}

type Permission struct{ ID, Name string }

type Access struct {
	Missing []string  // Perm… values
	Expires time.Time // zero: unknown or never
}

// The main branch is not among them.
type Branches struct {
	// Items name every branch, so an absent one is gone.
	Complete bool
	Items    []Branch
}

type Branch struct {
	Name string
	Head string // the commit id
	// False for a branch whose head the board knows, or one left over a call's limit.
	Read bool
	// commits the branch has and the main branch does not
	Total int
	// newest first; fewer than Total for a long branch
	Commits []Commit
}

type Commit struct {
	SHA     string
	Message string
	Author  string
	At      string // RFC 3339
}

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
	Branch string // empty when the branch is not in the repository itself
	// A branch of the repository or a fork by one of its people. The board links no other: anyone may open a pull
	// request from a fork and name any issue.
	Trusted bool
}

// "", "passed", "failed" or "running"
type Tests string

const (
	Passed  Tests = "passed"
	Failed  Tests = "failed"
	Running Tests = "running"
)

var (
	ErrToken = errors.New("token")
	// servers do not tell a missing thing from one the token does not see
	ErrNotFound = errors.New("missing")
	// no usable answer
	ErrNetwork = errors.New("net")
)

// the token lacks a permission
type MissingError struct{ Permission string }

func (e MissingError) Error() string { return "missing permission " + e.Permission }

// Ask nothing with this token until then; a result returned with it is usable.
type LimitError struct{ Until time.Time }

func (LimitError) Error() string { return "limit" }
