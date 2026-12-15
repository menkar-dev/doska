package jql

import (
	"context"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/store"
)

// Статус в сохранённом фильтре лежит номером: литерал #12 или #12/15 (один ключ в нескольких процессах). Ввод и
// показ остаются ключами, поэтому переименование ключа фильтр не ломает. Литерал годится и в обычном запросе.

func init() { store.RewriteJQLStatuses = RewriteStatuses }

var statusIDLit = regexp.MustCompile(`^#[0-9]+(/[0-9]+)*$`)

func statusLitIDs(s string) []int64 {
	var ids []int64
	for _, p := range strings.Split(s[1:], "/") {
		n, _ := strconv.ParseInt(p, 10, 64)
		ids = append(ids, n)
	}
	return ids
}

type edit struct {
	from, to int
	text     string
}

// statusRewrite — замены, которые условия status просят сделать в исходном тексте.
type statusRewrite struct {
	toID  bool // true — ключи в номера (сохранение), false — номера в ключи (показ)
	edits []edit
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
	if len(rw.edits) == 0 {
		return trimmed, nil
	}
	sort.Slice(rw.edits, func(i, j int) bool { return rw.edits[i].from < rw.edits[j].from })
	rs := []rune(trimmed)
	var b strings.Builder
	at := 0
	for _, e := range rw.edits {
		b.WriteString(string(rs[at:e.from]))
		b.WriteString(e.text)
		at = e.to
	}
	b.WriteString(string(rs[at:]))
	return b.String(), nil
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
		parts := make([]string, len(ids))
		for i, id := range ids {
			parts[i] = strconv.FormatInt(id, 10)
		}
		rw.edits = append(rw.edits, edit{v.pos - 1, v.end, "#" + strings.Join(parts, "/")})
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
