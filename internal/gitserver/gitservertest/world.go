// Package gitservertest is the contract every connector must pass. A connector brings a stub of its server that shows
// a World in the server's own protocol; Run then asks the connector about it.
package gitservertest

import (
	"fmt"
	"sync"

	"github.com/menkar-dev/doska/internal/gitserver"
)

// World is what the stub server holds. A test changes it between calls under Lock.
type World struct {
	sync.Mutex
	Token string
	// Tokens are accepted besides Token; a list limits one to those repositories, nil does not.
	Tokens map[string][]string
	Repos  map[string]*Repo // by path
	// Denied permissions of the token (gitserver.Perm… values).
	Denied map[string]bool
	// Mode is "" or one of: "token" (refused), "closed" (the repositories refuse the token), "limit", "broken" (no usable answer), "redirect" (to another host).
	Mode string
	// Elsewhere is where "redirect" points: a server that must never be asked.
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
	// Own are the commits the main branch has not, newest first; Base is the commit of the main branch it left.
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
	// Fork: the branch is in another repository; Member: its author is one of the repository's people.
	Fork, Member bool
	// Unlisted: only asked by number.
	Unlisted bool
}

// New makes a world whose stub accepts @token.
func New(token string) *World {
	return &World{Token: token, Repos: map[string]*Repo{}, Denied: map[string]bool{}, Tokens: map[string][]string{}}
}

// SHA is the id of the n-th commit of a test.
func SHA(n int) string { return fmt.Sprintf("%040x", n) }

// Repo adds a repository whose main branch has @main commits.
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

// Branch adds commits above the tip of the main branch, their ids from @first; messages are given newest first.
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
