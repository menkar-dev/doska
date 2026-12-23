package jql

import (
	"context"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Fix — вариант исправления запроса: что показать и запрос целиком.
type Fix struct {
	Text  string `json:"text"`
	Query string `json:"query"`
}

const (
	fixMax      = 3
	fixTries    = 24 // потолок пробных разборов на один ошибочный запрос
	fixTextMax  = 60
	fixTextSide = 24
)

// Explain — ошибка разбора всего запроса с вариантами исправления; nil — запрос разбирается.
func (g *Suggester) Explain(ctx context.Context, q string) (*SuggestError, error) {
	if strings.TrimSpace(q) == "" {
		return nil, nil
	}
	err := g.repo.ValidateJQL(ctx, q)
	if err == nil {
		return nil, nil
	}
	if i18n.ErrCode(err) == 500 {
		return nil, err
	}
	lead := len([]rune(q)) - len([]rune(strings.TrimLeftFunc(q, unicode.IsSpace)))
	se := splitJQLError(err, lead)
	if len(q) <= JqlMaxLen {
		se.Fixes = g.fixes(ctx, q, se)
	}
	return se, nil
}

// fixer копит варианты: каждый разбирается целиком, не разобравшийся выбрасывается.
type fixer struct {
	g     *Suggester
	ctx   context.Context
	q     string
	rs    []rune
	tried map[string]bool
	out   []Fix
}

func (f *fixer) try(candidate string) {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" || len(f.out) >= fixMax || len(f.tried) >= fixTries || f.tried[candidate] || candidate == strings.TrimSpace(f.q) {
		return
	}
	f.tried[candidate] = true
	if f.g.repo.ValidateJQL(f.ctx, candidate) == nil {
		f.out = append(f.out, Fix{Text: fixText(f.q, candidate), Query: candidate})
	}
}

// replace — вариант с text на месте рун [from, to).
func (f *fixer) replace(from, to int, text string) {
	f.try(string(f.rs[:from]) + text + string(f.rs[to:]))
}

// remove убирает [from, to) вместе с лишним пробелом.
func (f *fixer) remove(from, to int) {
	head, tail := strings.TrimRightFunc(string(f.rs[:from]), unicode.IsSpace), strings.TrimLeftFunc(string(f.rs[to:]), unicode.IsSpace)
	if head != "" && tail != "" && !strings.HasSuffix(head, "(") && !strings.HasPrefix(tail, ")") && !strings.HasPrefix(tail, ",") {
		head += " "
	}
	f.try(head + tail)
}

// fixText — запрос целиком, а длинный — кусок вокруг первого отличия.
func fixText(q, fixed string) string {
	a, b := []rune(strings.TrimSpace(q)), []rune(fixed)
	if len(b) <= fixTextMax {
		return fixed
	}
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	from, to := max(0, i-fixTextSide), min(len(b), i+fixTextSide)
	s := string(b[from:to])
	if from > 0 {
		s = "…" + s
	}
	if to < len(b) {
		s += "…"
	}
	return s
}

var fixOperators = []struct{ bad, good string }{
	{"==", "="}, {"&&", "AND"}, {"||", "OR"}, {"=>", ">="}, {"=<", "<="}, {"<>", "!="}, {"=!", "!="}, {"=~", "~"},
}

// normalizeOperators — чужие операторы вне кавычек заменены на свои.
func normalizeOperators(q string) string {
	rs := []rune(q)
	var b []rune
	var quote rune
next:
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case quote != 0:
			if r == '\\' && i+1 < len(rs) {
				b = append(b, r)
				i++
				r = rs[i]
			} else if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
		case i+1 < len(rs):
			for _, o := range fixOperators {
				if string(rs[i:i+2]) != o.bad {
					continue
				}
				if len(b) > 0 && !unicode.IsSpace(b[len(b)-1]) {
					b = append(b, ' ')
				}
				b = append(b, []rune(o.good)...)
				if i+2 < len(rs) && !unicode.IsSpace(rs[i+2]) {
					b = append(b, ' ')
				}
				i++
				continue next
			}
		}
		b = append(b, r)
	}
	return string(b)
}

var fixKeywords = []string{"AND", "OR", "NOT", "IN", "IS", "EMPTY", "ORDER", "BY", "ASC", "DESC"}

func isKeyword(t sTok, kws ...string) bool {
	return slices.ContainsFunc(kws, t.is)
}

// fixes — варианты по виду ошибки, от уверенных к сомнительным.
func (g *Suggester) fixes(ctx context.Context, q string, se *SuggestError) []Fix {
	f := &fixer{g: g, ctx: ctx, q: q, rs: []rune(q), tried: map[string]bool{}}
	toks := scanSuggest(f.rs)
	at := -1 // токен на месте ошибки; len(toks) — конец запроса
	if se.Pos > 0 {
		at = len(toks)
		for i, t := range toks {
			if t.start >= se.Pos-1 {
				at = i
				break
			}
		}
	}

	f.try(normalizeOperators(q))
	f.quotes(toks)
	f.parens(toks)
	if at >= 0 && at < len(toks) {
		f.names(toks[at], se)
	}
	switch se.Key {
	case "err.jql.unexpected", "err.jql.paren_unclosed", "err.jql.expected_operator", "err.jql.expected_in",
		"err.jql.expected_empty", "err.jql.expected_by", "err.jql.expected_comma", "err.jql.expected_value",
		"err.jql.expected_value_quoted", "err.jql.expected_field", "err.jql.expected_list":
		f.structure(toks, at, se.Key)
	}
	return f.out
}

func (f *fixer) quotes(toks []sTok) {
	n := len(toks)
	if n == 0 || !toks[n-1].open {
		return
	}
	open := toks[n-1].start
	quote := string(f.rs[open])
	f.try(f.q + quote)
	// Кавычку забыли в середине: закрыть перед следующим союзом или скобкой.
	rest := strings.ToLower(string(f.rs[open+1:]))
	for _, mark := range []string{" and ", " or ", " order ", ")", ","} {
		if i := strings.Index(rest, mark); i >= 0 {
			p := open + 1 + len([]rune(rest[:i]))
			f.replace(p, p, quote)
		}
	}
}

func (f *fixer) parens(toks []sTok) {
	depth, order := 0, -1
	for _, t := range toks {
		switch {
		case t.kind == jLP:
			depth++
		case t.kind == jRP:
			depth--
		case t.is("order") && order < 0:
			order = t.start
		}
	}
	if depth <= 0 {
		return
	}
	tail := strings.Repeat(")", depth)
	if order >= 0 {
		f.try(strings.TrimRightFunc(string(f.rs[:order]), unicode.IsSpace) + tail + " " + string(f.rs[order:]))
		return
	}
	f.try(f.q + tail)
}

// names — опечатка в имени: поле, значение из справочника, функция.
func (f *fixer) names(t sTok, se *SuggestError) {
	var words []string
	quote := false
	switch se.Key {
	case "err.jql.no_field":
		for _, s := range SuggestFields {
			words = append(words, s.Name)
		}
	case "err.jql.status_unknown":
		sts, err := f.g.repo.Statuses(f.ctx, nil)
		if err != nil {
			return
		}
		for _, s := range sts {
			words = append(words, s.Key)
		}
		for _, s := range sts {
			words = append(words, s.Label)
		}
		quote = true
	case "err.jql.no_project":
		ps, err := f.g.repo.Projects(f.ctx)
		if err != nil {
			return
		}
		for _, p := range ps {
			words = append(words, p.Key)
		}
		for _, p := range ps {
			words = append(words, p.Name)
		}
		quote = true
	case "err.jql.no_sort":
		words = strings.Split(JqlOrderNames, ", ")
	case "err.jql.no_flag":
		words = []string{"blocked"}
	case "err.jql.type":
		for _, k := range store.TaskTypes {
			words = append(words, k.Key)
		}
	case "err.jql.priority":
		words = []string{"P0", "P1", "P2", "P3"}
	case "err.jql.category":
		for _, c := range workflow.Categories {
			words = append(words, c.Key)
		}
	case "err.jql.assignee_func":
		words = []string{"currentUser"}
	case "err.jql.sprint_func":
		words = []string{"openSprints", "futureSprints", "closedSprints"}
	case "err.jql.version_func":
		words = []string{"releasedVersions", "unreleasedVersions"}
	case "err.jql.date_func":
		words = []string{"now", "startOfDay", "startOfWeek", "startOfMonth"}
	default:
		return
	}
	for _, w := range nearest(t.s, words) {
		if quote {
			w = QuoteJQL(w)
		}
		f.replace(t.start, t.end, w)
	}
}

// structure — опечатка в ключевом слове, пропущенный оператор, кавычки вокруг нескольких слов, лишнее слово.
func (f *fixer) structure(toks []sTok, at int, key string) {
	if at < 0 {
		return
	}
	word := func(i int) bool { return i >= 0 && i < len(toks) && toks[i].kind == jWord }
	for _, i := range []int{at, at - 1} {
		if !word(i) || isKeyword(toks[i], fixKeywords...) {
			continue
		}
		for _, w := range nearest(toks[i].s, fixKeywords) {
			f.replace(toks[i].start, toks[i].end, w)
		}
	}
	// «status = In Progress» — значение из нескольких слов без кавычек.
	if key == "err.jql.unexpected" && word(at) {
		plain := func(i int) bool { return word(i) && !isKeyword(toks[i], "and", "or", "order") }
		from, to := at, at
		for plain(from - 1) {
			from--
		}
		for plain(to + 1) {
			to++
		}
		if from < to && from > 0 && (toks[from-1].kind == jOp || toks[from-1].kind == jLP || toks[from-1].kind == jComma) {
			f.replace(toks[from].start, toks[to].end, QuoteJQL(string(f.rs[toks[from].start:toks[to].end])))
		}
	}
	if word(at) {
		switch key {
		case "err.jql.expected_operator":
			f.replace(toks[at].start, toks[at].start, "= ")
		case "err.jql.expected_by":
			f.replace(toks[at].start, toks[at].start, "BY ")
		case "err.jql.unexpected":
			f.replace(toks[at].start, toks[at].start, "AND ")
		}
	}
	// Лишнее: на месте ошибки или перед ним. NOT и строки не выкидываем — это меняет смысл.
	for _, i := range []int{at, at - 1} {
		if i < 0 || i >= len(toks) || toks[i].kind == jStr || toks[i].is("not") {
			continue
		}
		f.remove(toks[i].start, toks[i].end)
		if word(i) && i > 0 && isKeyword(toks[i-1], "and", "or") {
			f.remove(toks[i-1].start, toks[i].end)
		}
	}
}

// nearest — имена из words, похожие на s, ближние первыми; без учёта регистра.
func nearest(s string, words []string) []string {
	ls := []rune(strings.ToLower(s))
	limit := 1
	switch {
	case len(ls) >= 10:
		limit = 3
	case len(ls) >= 5:
		limit = 2
	}
	type hit struct {
		w string
		d int
	}
	var hits []hit
	seen := map[string]bool{}
	for _, w := range words {
		lw := []rune(strings.ToLower(w))
		if seen[string(lw)] {
			continue
		}
		seen[string(lw)] = true
		d := distance(ls, lw)
		if d > 0 && d <= limit && d < len(ls) {
			hits = append(hits, hit{w, d})
		} else if len(ls) >= 4 && len(lw) > len(ls) && strings.HasPrefix(string(lw), string(ls)) {
			hits = append(hits, hit{w, limit + 1})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].d < hits[j].d })
	var out []string
	for _, h := range hits {
		if len(out) < fixMax && h.d <= hits[0].d+1 {
			out = append(out, h.w)
		}
	}
	return out
}

// distance — Дамерау–Левенштейн: перестановка соседних букв — одна правка.
func distance(a, b []rune) int {
	if d := len(a) - len(b); d > 3 || d < -3 {
		return 4
	}
	var prev2 []int
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1)
			}
		}
		prev2, prev = prev, cur
	}
	return prev[len(b)]
}
