// Package gitservertest is the contract of every connector: its stub serves a World in the server's protocol
// and Run asks the connector about it.
package gitservertest

import (
	"fmt"
	"sync"

	"github.com/menkar-dev/doska/internal/gitserver"
)

// A test changes it between calls under Lock.
type World struct {
	sync.Mutex
	Token string
	// accepted besides Token; a list limits one to those repositories, nil does not
	Tokens map[string][]string
	Repos  map[string]*Repo // by path
	// gitserver.Perm… values the token is denied
	Denied map[string]bool
	// "" or "token" (refused), "closed" (repositories refuse it), "limit", "broken" (no usable answer), "redirect"
	Mode string
	// where "redirect" points; that server must never be asked
	Elsewhere string
}

type Repo struct {
	Main     []Commit // newest first
	Branches []Branch
	Pulls    []Pull
	Tests    map[string]gitserver.Tests // by commit
}

type Commit struct {
	SHA, Message, Author string
	Parents              []string
}

type Branch struct {
	Name string
	// commits the main branch lacks, newest first; Base is where the branch left it
	Own  []Commit
	Base string
}

func (b Branch) Head() string {
	if len(b.Own) > 0 {
		return b.Own[0].SHA
	}
	return b.Base
}

type Pull struct {
	Number       int
	Title, State string // gitserver.Open, Merged or Closed
	Branch       string
	Head         string
	// Fork: a branch of another repository; Member: its author is one of the repository's people.
	Fork, Member bool
	// only asked by number
	Unlisted bool
}

// token is the one the stub accepts.
func New(token string) *World {
	return &World{Token: token, Repos: map[string]*Repo{}, Denied: map[string]bool{}, Tokens: map[string][]string{}}
}

// id of the n-th commit of a test
func SHA(n int) string { return fmt.Sprintf("%040x", n) }

// main is the number of commits of the main branch.
func (w *World) Repo(path string, main int) *Repo {
	r := &Repo{Tests: map[string]gitserver.Tests{}}
	for i := main; i > 0; i-- {
		c := Commit{SHA: SHA(i), Message: fmt.Sprintf("main %d", i), Author: "Lydia"}
		if i > 1 {
			c.Parents = []string{SHA(i - 1)}
		}
		r.Main = append(r.Main, c)
	}
	w.Repos[path] = r
	return r
}

// Adds commits above the main tip with ids from first; messages are newest first.
func (r *Repo) Branch(name string, first int, messages ...string) {
	b := Branch{Name: name, Base: r.Main[0].SHA}
	parent := b.Base
	for i := len(messages) - 1; i >= 0; i-- {
		c := Commit{SHA: SHA(first + len(messages) - 1 - i), Message: messages[i], Author: "Pat", Parents: []string{parent}}
		parent = c.SHA
		b.Own = append([]Commit{c}, b.Own...)
	}
	for i, x := range r.Branches {
		if x.Name == name {
			r.Branches[i] = b
			return
		}
	}
	r.Branches = append(r.Branches, b)
}
