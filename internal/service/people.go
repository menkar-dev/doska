package service

import (
	"context"
	"strings"

	"github.com/menkar-dev/doska/internal/issue"
)

// The signature stays the key in data.
type Shown struct {
	Name     string
	Kind     string
	Disabled bool
}

// People is the directory by signature, read once per page.
type People map[string]Shown

// No right check: pages only look up signatures they already show.
func (s *UserService) People(ctx context.Context) (People, error) {
	us, err := s.repo.Users(ctx)
	if err != nil {
		return nil, err
	}
	p := make(People, len(us))
	for _, u := range us {
		p[u.Author] = Shown{Name: u.Name, Kind: u.Kind, Disabled: u.Disabled}
	}
	return p, nil
}

// The signature stands in for an unknown, disabled or unnamed account.
func (p People) Name(sig string) string {
	if x, ok := p[sig]; ok && !x.Disabled && x.Name != "" {
		return x.Name
	}
	return sig
}

func (p People) Title(sig string) string {
	if n := p.Name(sig); n != sig {
		return n + " (" + sig + ")"
	}
	return sig
}

// A signature without a row is an agent unless it is the owner's.
func (p People) IsAgent(sig string) bool {
	if x, ok := p[sig]; ok {
		return x.Kind == KindAgent
	}
	return sig != "" && sig != issue.Owner()
}

// Resolve matches a typed display name only among the offered signatures and only when unambiguous.
func (p People) Resolve(v string, offered []string) string {
	v = strings.TrimSpace(v)
	found := ""
	for _, sig := range offered {
		if strings.EqualFold(sig, v) {
			return sig
		}
	}
	for _, sig := range offered {
		if strings.EqualFold(p.Name(sig), v) {
			if found != "" {
				return v
			}
			found = sig
		}
	}
	if found != "" {
		return found
	}
	return v
}
