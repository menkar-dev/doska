package jql

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// ruleQuery is a query of an extension: a question mark is a value and never a word of JQL, and it does not search by
// text, which would hold the write.
type ruleQuery struct {
	values []string
	marks  int
	made   *madeIssue // answer about it instead of writing SQL
}

func init() { store.CompileRuleJQL = compileRuleJQL }

func compileRuleJQL(ctx context.Context, q store.Querier, src string, values []string, now time.Time) (*store.JQLQuery, error) {
	return compileRule(ctx, &jqlCompiler{q: q, now: now, rule: &ruleQuery{values: values}}, src)
}

func compileRule(ctx context.Context, c *jqlCompiler, src string) (*store.JQLQuery, error) {
	out, err := c.compile(ctx, src)
	if err == nil && c.rule.marks != len(c.rule.values) {
		err = i18n.Invalid("err.jql.rule_values", c.rule.marks, len(c.rule.values))
	}
	return out, err
}

func (r *ruleQuery) next(t jqlTok) (jqlVal, error) {
	v := jqlVal{quoted: true, given: true, pos: t.pos, end: t.end}
	if r.marks < len(r.values) {
		v.s = r.values[r.marks]
	}
	r.marks++
	return v, nil
}

func (r *ruleQuery) apply(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if r.marks > len(r.values) {
		return "", nil, i18n.Invalid("err.jql.rule_values", r.marks, len(r.values))
	}
	f := fieldByName[strings.ToLower(name)]
	if op == "~" || op == "!~" || f != nil && f.Type == FieldText && f.System {
		return "", nil, jqlErr(pos, "err.jql.rule_text", name)
	}
	if r.made == nil {
		return JqlFields[strings.ToLower(name)](ctx, c, name, op, vals, pos)
	}
	ok, err := r.made.match(c, f, name, op, vals, pos)
	return condOf[ok], nil, err
}

func (v jqlVal) isMe() bool { return !v.given && strings.EqualFold(strings.TrimSpace(v.s), "me") }

func (v jqlVal) person() string {
	if v.given && strings.EqualFold(strings.TrimSpace(v.s), "me") {
		return "me"
	}
	return store.NormAssignee(v.s)
}

// madeIssue is an issue of a made-up board.
type madeIssue struct {
	*issue.RuleNeighbour
	statuses []workflow.WStatus
}

var condOf = map[bool]string{true: "1", false: "0"}

// the parser joins conditions this way
var condSteps = strings.NewReplacer("(1 AND 1)", "1", "(1 AND 0)", "0", "(0 AND 1)", "0", "(0 AND 0)", "0",
	"(1 OR 1)", "1", "(1 OR 0)", "1", "(0 OR 1)", "1", "(0 OR 0)", "0", jqlNot("1"), "0", jqlNot("0"), "1")

// MatchRuleQuery answers a query of a rule on a made-up board, in the order of the list: the same grammar and the fields
// that such an issue has.
func MatchRuleQuery(src string, values []string, now time.Time, list []*issue.RuleNeighbour, statuses []workflow.WStatus) ([]*issue.RuleNeighbour, error) {
	var out []*issue.RuleNeighbour
	probe := &issue.RuleNeighbour{State: &issue.State{}, Status: &workflow.WStatus{}}
	for i, n := range append([]*issue.RuleNeighbour{probe}, list...) { // an empty board says about a mistake too
		c := &jqlCompiler{now: now, rule: &ruleQuery{values: values, made: &madeIssue{n, statuses}}}
		q, err := compileRule(context.Background(), c, src)
		if err != nil {
			return nil, err
		}
		cond := q.Where
		for {
			less := condSteps.Replace(cond)
			if less == cond {
				break
			}
			cond = less
		}
		if i > 0 && cond != "0" {
			out = append(out, n)
		}
	}
	return out, nil
}

// neverEmpty have an error of their own for "is empty".
var neverEmpty = map[string]string{"status": "err.jql.status_empty", "category": "err.jql.category_empty",
	"type": "err.jql.type_empty", "priority": "err.jql.priority_ops", "key": "err.jql.key_empty"}

func (m *madeIssue) match(c *jqlCompiler, f *FieldDesc, name, op string, vals []jqlVal, pos int) (bool, error) {
	unknown := jqlErr(pos, "err.jql.rule_test", name)
	if f == nil || slices.ContainsFunc(vals, func(v jqlVal) bool { return v.fn }) && f.Type != FieldDate {
		return false, unknown
	}
	s, empty := m.State, op == "empty" || op == "not empty"
	if key := neverEmpty[f.Key]; key != "" && empty {
		return false, jqlErr(pos, key)
	}
	number := func(have *int, parse func(string) (int, error), sign int, wrong string) (bool, error) {
		if empty {
			return (have == nil) == (op == "empty"), nil
		}
		hit := false
		for _, v := range vals {
			n, err := parse(v.s)
			if err != nil {
				return false, jqlErr(v.pos, wrong, v.s)
			}
			hit = hit || have != nil && compared(op, sign*cmp.Compare(*have, n))
		}
		return hit != negative(op), nil
	}
	date := func(have string) (bool, error) {
		if err := cmpOp(name, op, pos); err != nil {
			return false, err
		}
		if empty {
			return (have == "") == (op == "empty"), nil
		}
		at, _, err := c.when(vals[0])
		if err != nil {
			return false, err
		}
		return (have != "" && compared(op, strings.Compare(have, at.Format(store.DateLayout)))) != negative(op), nil
	}
	among := func(have []string, norm func(jqlVal) (string, error)) (bool, error) {
		if err := eqOnly(name, op, pos); err != nil {
			return false, err
		}
		if empty {
			return (len(have) == 0) == (op == "empty"), nil
		}
		hit := false
		for _, v := range vals {
			want, err := norm(v)
			if err != nil {
				return false, err
			}
			hit = hit || slices.Contains(have, want)
		}
		return hit != negative(op), nil
	}
	one := func(s string) []string {
		if s == "" {
			return nil
		}
		return []string{s}
	}
	plain := func(v jqlVal) (string, error) { return v.s, nil }
	switch f.Key {
	case "status":
		return among([]string{m.Status.Key}, func(v jqlVal) (string, error) {
			for _, st := range m.statuses {
				if strings.EqualFold(st.Key, v.s) || strings.EqualFold(st.Label, v.s) {
					return st.Key, nil
				}
			}
			keys := make([]string, len(m.statuses))
			for i, st := range m.statuses {
				keys[i] = st.Key
			}
			return "", jqlErr(v.pos, "err.jql.status_unknown", v.s, strings.Join(keys, ", "))
		})
	case "category":
		return among([]string{m.Status.Category}, func(v jqlVal) (string, error) {
			if k := strings.ToLower(v.s); workflow.ValidCategory(k) {
				return k, nil
			}
			return "", jqlErr(v.pos, "err.jql.category", v.s)
		})
	case "type":
		types, err := c.types(context.Background())
		if err != nil {
			return false, err
		}
		return among([]string{s.Type}, func(v jqlVal) (string, error) {
			t, err := types.Norm(v.s)
			if err != nil {
				err = jqlErr(v.pos, "err.jql.type", v.s, strings.Join(types.Keys(), ", "))
			}
			return t, err
		})
	case "priority":
		return number(&s.Priority, issue.ParsePriority, -1, "err.jql.priority")
	case "estimate":
		if err := cmpOp(name, op, pos); err != nil {
			return false, err
		}
		return number(s.Points, strconv.Atoi, 1, "err.jql.estimate")
	case "due":
		return date(s.Due)
	case "start":
		return date(s.Start)
	case "assignee":
		return among(one(s.Assignee), func(v jqlVal) (string, error) {
			if v.isMe() {
				return "", unknown
			}
			return v.person(), nil
		})
	case "label":
		return among(m.Labels, func(v jqlVal) (string, error) {
			return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(v.s), "#")), nil
		})
	case "sprint":
		return among(one(s.SprintName), plain)
	case "fixVersion":
		return among(one(s.FixVersion), plain)
	case "project":
		return among([]string{s.Project}, plain)
	case "key":
		return among([]string{s.Key}, plain)
	case "parent":
		return among(one(m.Parent), plain)
	}
	return false, unknown
}

func negative(op string) bool { return op == "!=" || op == "not in" }

// compared reads != as =: it is turned over with the rest of the negative ones.
func compared(op string, sign int) bool {
	switch op {
	case ">":
		return sign > 0
	case ">=":
		return sign >= 0
	case "<":
		return sign < 0
	case "<=":
		return sign <= 0
	}
	return sign == 0
}
