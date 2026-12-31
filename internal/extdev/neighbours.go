package extdev

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/workflow"
)

// neighbour is an issue of the made-up board.
type neighbour struct {
	issue.RuleNeighbour
	given map[string]any
	links map[string][]string // of the issue to others, by the word of luaapi
}

var linkFields = []string{luaapi.RelBlocks, luaapi.RelRelatesTo, luaapi.RelDuplicates}

func (b *Board) setIssues(v any) error {
	list, _ := v.([]any)
	for i, v := range list {
		m := v.(map[string]any)
		at := func(err error) error { return fmt.Errorf("board.issues[%d]: %w", i+1, err) }
		var in struct {
			Key, Status, Parent string
		}
		if err := decode(m, &in); err != nil {
			return at(err)
		}
		st := b.status(in.Status)
		switch {
		case in.Key == "":
			return at(errors.New("an issue needs a key"))
		case b.issue(in.Key) != nil:
			return at(fmt.Errorf("the key %s is given twice", in.Key))
		case st == nil:
			return at(fmt.Errorf("the board has no status %q", in.Status))
		}
		// the fields are read as those of the issue of a case
		one := &Case{Board: b, From: in.Status, Issue: map[string]any{}, Event: luaapi.EventStatus}
		n := &neighbour{given: m, links: map[string][]string{}}
		for k, v := range m {
			if slices.Contains(linkFields, k) {
				n.links[k] = texts(v)
			} else if k != "status" {
				one.Issue[k] = v
			}
		}
		f, change, err := one.facts()
		if err != nil {
			return at(errors.New(strings.TrimPrefix(err.Error(), "case.issue.")))
		}
		n.RuleNeighbour = issue.RuleNeighbour{State: change.State, Status: st, Labels: f.tags, Parent: in.Parent,
			Hidden: change.State.Project != b.Project}
		b.issues = append(b.issues, n)
	}
	return nil
}

func texts(v any) []string {
	list, _ := v.([]any)
	out := make([]string, len(list))
	for i, e := range list {
		out[i], _ = e.(string)
	}
	return out
}

func (b *Board) issue(key string) *neighbour {
	for _, n := range b.issues {
		if n.State.Key == key {
			return n
		}
	}
	return nil
}

// asCase is the issue of a case named by its key.
func (b *Board) asCase(key string) (map[string]any, error) {
	n := b.issue(key)
	if n == nil {
		return nil, fmt.Errorf("case.issue: the board has no issue %q", key)
	}
	out := maps.Clone(n.given)
	delete(out, "status")
	for _, k := range linkFields {
		delete(out, k)
	}
	for field, kind := range map[string]string{"subtasks_open": luaapi.RelSubtasks, "blockers_open": luaapi.RelBlockedBy} {
		open := 0
		for _, x := range b.related(key, kind) {
			if !workflow.IsClosed(x.Status.Category) {
				open++
			}
		}
		out[field] = open
	}
	return out, nil
}

func (b *Board) related(key, kind string) []*issue.RuleNeighbour {
	own := b.issue(key)
	var out, closed []*issue.RuleNeighbour
	for _, n := range b.issues {
		var ok bool
		to := func(kind string) bool { return own != nil && slices.Contains(own.links[kind], n.State.Key) }
		from := func(kind string) bool { return slices.Contains(n.links[kind], key) }
		switch kind {
		case luaapi.RelSubtasks:
			ok = n.Parent == key
		case luaapi.RelBlocks, luaapi.RelDuplicates:
			ok = to(kind)
		case luaapi.RelBlockedBy:
			ok = from(luaapi.RelBlocks)
		case luaapi.RelDuplicatedBy:
			ok = from(luaapi.RelDuplicates)
		case luaapi.RelRelatesTo:
			ok = to(kind) || from(kind)
		}
		switch {
		case ok && workflow.IsClosed(n.Status.Category):
			closed = append(closed, &n.RuleNeighbour)
		case ok:
			out = append(out, &n.RuleNeighbour)
		}
	}
	out = append(out, closed...)
	return out[:min(len(out), luaapi.MaxFound)]
}

func (f *facts) RuleIssue(_ context.Context, key, project string, _ time.Duration) (*issue.RuleNeighbour, error) {
	if n := f.made.issue(key); n != nil && n.State.Project == project {
		return &n.RuleNeighbour, nil
	}
	return nil, nil
}

func (f *facts) RuleRelated(_ context.Context, _ int64, key, kind, _ string, _ time.Duration) ([]*issue.RuleNeighbour, error) {
	return f.made.related(key, kind), nil
}

func (f *facts) RuleSearch(_ context.Context, query string, values []string, project string, _ time.Duration) ([]*issue.RuleNeighbour, int, error) {
	now, err := time.Parse(time.DateOnly, f.board.Today)
	if err != nil {
		return nil, 0, i18n.Invalid("err.jql.rule_test", "today")
	}
	var list []*issue.RuleNeighbour
	for _, n := range f.made.issues {
		if n.State.Project == project {
			list = append(list, &n.RuleNeighbour)
		}
	}
	list, err = jql.MatchRuleQuery(query, values, now, list, f.made.Statuses)
	return list[:min(len(list), luaapi.MaxFound)], len(list), err
}
