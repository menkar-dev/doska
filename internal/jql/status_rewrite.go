package jql

import (
	"context"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// A saved filter keeps a status by number (#12, #12/15 for one key in several processes) and shows keys,
// so renaming a key does not break it.

func init() {
	store.RewriteJQLStatuses = RewriteStatuses
	store.NarrowJQLStatuses = NarrowStatuses
}

// #3/11 means these statuses and all others of their keys; #3/11:name only those with the same key and label.
var statusIDLit = regexp.MustCompile(`^#[0-9]+(/[0-9]+)*(:name)?$`)

const exactSuffix = ":name"

func statusLitIDs(s string) (ids []int64, exact bool) {
	s, exact = strings.CutSuffix(s, exactSuffix)
	for _, p := range strings.Split(s[1:], "/") {
		n, _ := strconv.ParseInt(p, 10, 64)
		ids = append(ids, n)
	}
	return ids, exact
}

func statusLit(ids []int64, exact bool) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	lit := "#" + strings.Join(parts, "/")
	if exact {
		lit += exactSuffix
	}
	return lit
}

func (v jqlVal) isStatusID() bool { return !v.quoted && !v.fn && statusIDLit.MatchString(v.s) }

type edit struct {
	from, to int
	text     string
}

type statusRewrite struct {
	toID  bool // true turns keys into numbers (saving), false the reverse (display)
	edits []edit
	// set only in NarrowStatuses
	sight func(id int64) (int64, bool)
	facts store.JQLFacts
}

// A query that does not parse is an error.
func RewriteStatuses(ctx context.Context, q store.Querier, src string, now time.Time, toID bool) (string, error) {
	trimmed := strings.TrimSpace(src)
	if !toID && !strings.Contains(trimmed, "#") {
		return trimmed, nil
	}
	rw := &statusRewrite{toID: toID}
	if _, err := compileJQL(ctx, q, trimmed, now, rw); err != nil {
		return "", err
	}
	return rw.apply(trimmed), nil
}

// A foreign number is dropped or replaced by a visible status of its key; none left in a condition is an error.
func NarrowStatuses(ctx context.Context, q store.Querier, src string, now time.Time, sight func(int64) (int64, bool)) (string, store.JQLFacts, error) {
	rw := &statusRewrite{sight: sight}
	trimmed := strings.TrimSpace(src)
	out, err := compileJQL(ctx, q, trimmed, now, rw)
	if err != nil {
		return "", store.JQLFacts{}, err
	}
	rw.facts.NamesProject = out.Projects
	return rw.apply(trimmed), rw.facts, nil
}

// The number of a deleted status stays.
func (c *jqlCompiler) narrowStatuses(ctx context.Context, vals []jqlVal) error {
	if c.rw == nil || c.rw.sight == nil {
		return nil
	}
	kept := false
	for i, v := range vals {
		if !v.isStatusID() {
			kept = true
			continue
		}
		var ids []int64
		foreign := false
		all, exact := statusLitIDs(v.s)
		for _, id := range all {
			vis, exists := c.rw.sight(id)
			if exact && vis != id {
				vis = 0 // the visible status of this key may have another name
			}
			foreign = foreign || exists && vis == 0
			if vis != 0 && !slices.Contains(ids, vis) {
				ids = append(ids, vis)
			}
		}
		switch {
		case len(ids) > 0:
			c.rw.edits = append(c.rw.edits, edit{v.pos - 1, v.end, statusLit(ids, exact)})
		case !foreign:
		case kept: // with the comma before it
			c.rw.edits = append(c.rw.edits, edit{vals[i-1].end, v.end, ""})
			continue
		case i+1 < len(vals): // with the comma after it
			c.rw.edits = append(c.rw.edits, edit{v.pos - 1, vals[i+1].pos - 1, ""})
			continue
		default:
			return jqlErr(v.pos, "err.jql.status_unknown", v.s, store.StatusKeysHint(ctx, c.q))
		}
		kept = true
	}
	return nil
}

func (rw *statusRewrite) apply(src string) string {
	if len(rw.edits) == 0 {
		return src
	}
	sort.Slice(rw.edits, func(i, j int) bool { return rw.edits[i].from < rw.edits[j].from })
	rs := []rune(src)
	var b strings.Builder
	at := 0
	for _, e := range rw.edits {
		b.WriteString(string(rs[at:e.from]))
		b.WriteString(e.text)
		at = e.to
	}
	b.WriteString(string(rs[at:]))
	return b.String()
}

func (c *jqlCompiler) noteStatusIDs(v jqlVal, ids []int64, exact bool) {
	if v.fn || statusIDLit.MatchString(v.s) || len(ids) == 0 {
		return
	}
	c.rw.edits = append(c.rw.edits, edit{v.pos - 1, v.end, statusLit(ids, exact)})
}

// one label for all, or else the keys that say the same and the labels of the rest
func statusNames(found []issue.Status, wide bool) []string {
	var keys, labels []string
	for _, st := range found {
		if !slices.Contains(keys, st.Key) {
			keys = append(keys, st.Key)
		}
		if !slices.ContainsFunc(labels, func(l string) bool { return strings.EqualFold(l, st.Label) }) {
			labels = append(labels, st.Label)
		}
	}
	if wide && len(keys) == 1 {
		return keys
	}
	return labels
}

// several names on display turn = and != into in and not in
func (c *jqlCompiler) noteStatusNames(op string, v jqlVal, keys []string) {
	rw := c.rw
	if v.fn || len(keys) == 0 {
		return
	}
	lits := make([]string, len(keys))
	for i, k := range keys {
		lits[i] = quoteJQLValue(k)
	}
	text := strings.Join(lits, ", ")
	if len(keys) > 1 && (op == "=" || op == "!=") {
		word := "in"
		if op == "!=" {
			word = "not in"
		}
		rw.edits = append(rw.edits, edit{c.op.pos - 1, c.op.end, word}, edit{v.pos - 1, v.end, "(" + text + ")"})
		return
	}
	rw.edits = append(rw.edits, edit{v.pos - 1, v.end, text})
}

var plainJQLWord = regexp.MustCompile(`^[A-Za-z0-9_.:\-]+$`)

func quoteJQLValue(s string) string {
	if plainJQLWord.MatchString(s) && !strings.EqualFold(s, "and") && !strings.EqualFold(s, "or") && !strings.EqualFold(s, "order") {
		return s
	}
	return strconv.Quote(s)
}
