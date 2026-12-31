package issue

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/nearest"
	"github.com/menkar-dev/doska/internal/workflow"
)

// RuleNeighbour is an issue a rule reads. Of a hidden one only Status.Category may be looked at.
type RuleNeighbour struct {
	State  *State
	Status *workflow.WStatus
	Labels []string
	Parent string
	Hidden bool
}

// NeighbourReads is what a rule reads besides its issue, within the time that is left. It sees one project.
type NeighbourReads interface {
	// RuleIssue is nil when the project has no such issue.
	RuleIssue(ctx context.Context, key, project string, left time.Duration) (*RuleNeighbour, error)
	// RuleRelated takes the issue by its number, or by its key when task is 0.
	RuleRelated(ctx context.Context, task int64, key, kind, project string, left time.Duration) ([]*RuleNeighbour, error)
	// RuleSearch gives the first ones and how many there are.
	RuleSearch(ctx context.Context, jql string, values []string, project string, left time.Duration) ([]*RuleNeighbour, int, error)
}

var (
	// ErrRuleTime: a read did not end in the time of the rule.
	ErrRuleTime = errors.New("the read of a rule ran out of time")
	// ErrRuleRead: the database refused it; the write goes on.
	ErrRuleRead = errors.New("the board could not read this")
)

// RuleLostError: after the read the write itself cannot go on.
type RuleLostError struct{ Err error }

func (e *RuleLostError) Error() string { return e.Err.Error() }
func (e *RuleLostError) Unwrap() error { return e.Err }

// Read answers a function of luaapi.Reads; total is only of a search.
func (e *RuleEvent) Read(name string, args []any, left time.Duration) (value any, total int, err error) {
	board, project := e.tx.RuleBoard(), e.State.Project
	first, _ := args[0].(string)
	switch name {
	case luaapi.ReadIssue:
		if first == "" {
			return nil, 0, nil
		}
		n, err := e.tx.RuleIssue(e.ctx, strings.TrimSpace(first), project, left)
		if err != nil || n == nil {
			return nil, 0, readError(err)
		}
		return n.facts(board), 0, nil
	case luaapi.ReadRelated:
		kind, _ := args[1].(string)
		if !validRelation(kind) {
			hint := ""
			if near := nearest.Words(kind, luaapi.Relations, 1); len(near) > 0 {
				hint = fmt.Sprintf(", did you mean %q?", near[0])
			}
			return nil, 0, fmt.Errorf("%q is not one of %s%s", kind, strings.Join(luaapi.Relations, ", "), hint)
		}
		task := int64(0)
		if first == e.State.Key {
			task = e.Task
		}
		if first == "" && task == 0 {
			return []any{}, 0, nil
		}
		list, err := e.tx.RuleRelated(e.ctx, task, first, kind, project, left)
		return neighbours(list, board), 0, readError(err)
	}
	values := make([]string, len(args)-1)
	for i, v := range args[1:] {
		values[i] = valueText(v)
	}
	list, total, err := e.tx.RuleSearch(e.ctx, first, values, project, left)
	return neighbours(list, board), total, readError(err)
}

func validRelation(kind string) bool {
	for _, k := range luaapi.Relations {
		if k == kind {
			return true
		}
	}
	return false
}

// readError puts the errors of a query into the language of scripts.
func readError(err error) error {
	if errors.Is(err, i18n.ErrInvalid) || errors.Is(err, i18n.ErrNotFound) {
		return errors.New(i18n.ErrText(i18n.LangEN, err))
	}
	return err
}

func valueText(v any) string {
	if f, ok := v.(float64); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

func neighbours(list []*RuleNeighbour, board RuleBoard) []any {
	out := make([]any, len(list))
	for i, n := range list {
		out[i] = n.facts(board)
	}
	return out
}

func (n *RuleNeighbour) facts(board RuleBoard) map[string]any {
	if n.Hidden {
		return map[string]any{"hidden": true, "closed": workflow.IsClosed(n.Status.Category)}
	}
	out := issueFacts(n.State, n.Status, board)
	out["hidden"], out["labels"], out["parent"] = false, stringList(n.Labels), n.Parent
	return out
}
