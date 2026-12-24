package jql

import (
	"context"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// Статус в сохранённом фильтре лежит номером: литерал #12 или #12/15 (один ключ в нескольких процессах). Ввод и
// показ остаются ключами, поэтому переименование ключа фильтр не ломает. Литерал годится и в обычном запросе.

func init() {
	store.RewriteJQLStatuses = RewriteStatuses
	store.NarrowJQLStatuses = NarrowStatuses
}

var statusIDLit = regexp.MustCompile(`^#[0-9]+(/[0-9]+)*$`)

func statusLitIDs(s string) []int64 {
	var ids []int64
	for _, p := range strings.Split(s[1:], "/") {
		n, _ := strconv.ParseInt(p, 10, 64)
		ids = append(ids, n)
	}
	return ids
}

func statusLit(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return "#" + strings.Join(parts, "/")
}

func (v jqlVal) isStatusID() bool { return !v.quoted && !v.fn && statusIDLit.MatchString(v.s) }

type edit struct {
	from, to int
	text     string
}

// statusRewrite — замены, которые условия status просят сделать в исходном тексте.
type statusRewrite struct {
	toID  bool // true — ключи в номера (сохранение), false — номера в ключи (показ)
	edits []edit
	// sight — видимое читающему вместо номера (store.NarrowJQLStatuses); задан только в NarrowStatuses.
	sight func(id int64) (int64, bool)
	facts store.JQLFacts
}

// RewriteStatuses переписывает значения status в запросе: toID — ключи и подписи в номера, иначе номера в ключи.
// Остальной текст не трогается; запрос, который не разбирается, возвращается ошибкой.
func RewriteStatuses(ctx context.Context, q store.Querier, d store.Dialect, src string, now time.Time, toID bool) (string, error) {
	trimmed := strings.TrimSpace(src)
	if !toID && !strings.Contains(trimmed, "#") {
		return trimmed, nil
	}
	rw := &statusRewrite{toID: toID}
	if _, err := compileJQL(ctx, q, d, trimmed, now, rw); err != nil {
		return "", err
	}
	return rw.apply(trimmed), nil
}

// NarrowStatuses оставляет в запросе только видимые статусы: чужой номер уходит, а если у ключа есть видимый статус —
// заменяется его номером. Условие без видимых статусов и всё, что под читающим не разбирается, — ошибка.
func NarrowStatuses(ctx context.Context, q store.Querier, d store.Dialect, src string, now time.Time, sight func(int64) (int64, bool)) (string, store.JQLFacts, error) {
	rw := &statusRewrite{sight: sight}
	trimmed := strings.TrimSpace(src)
	out, err := compileJQL(ctx, q, d, trimmed, now, rw)
	if err != nil {
		return "", store.JQLFacts{}, err
	}
	rw.facts.NamesProject = out.Projects
	return rw.apply(trimmed), rw.facts, nil
}

// narrowStatuses — правки NarrowStatuses для значений одного условия. Номер удалённого статуса остаётся как есть.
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
		for _, id := range statusLitIDs(v.s) {
			vis, exists := c.rw.sight(id)
			foreign = foreign || exists && vis == 0
			if vis != 0 && !slices.Contains(ids, vis) {
				ids = append(ids, vis)
			}
		}
		switch {
		case len(ids) > 0:
			c.rw.edits = append(c.rw.edits, edit{v.pos - 1, v.end, statusLit(ids)})
		case !foreign:
		case kept: // вместе с запятой перед ним
			c.rw.edits = append(c.rw.edits, edit{vals[i-1].end, v.end, ""})
			continue
		case i+1 < len(vals): // вместе с запятой после него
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

// note записывает замену значения v; при показе нескольких ключей у = и != оператор становится in / not in.
func (c *jqlCompiler) noteStatus(op string, v jqlVal, ids []int64, keys []string) {
	rw := c.rw
	if rw == nil || v.fn {
		return
	}
	if rw.toID {
		if statusIDLit.MatchString(v.s) || len(ids) == 0 {
			return
		}
		rw.edits = append(rw.edits, edit{v.pos - 1, v.end, statusLit(ids)})
		return
	}
	if len(keys) == 0 {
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
