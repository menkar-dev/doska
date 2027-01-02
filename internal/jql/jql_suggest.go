package jql

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Positions are in runes from 0, except error.pos, which starts at 1 like in the compiler.

const SuggestMax = 20

type SuggestItem struct {
	Text     string `json:"text"`
	Insert   string `json:"insert"` // with quotes and spaces, replaces [from, to)
	Kind     string `json:"kind"`
	Category string `json:"category,omitempty"` // the process category for a status, otherwise what the item is
	Count    *int   `json:"count,omitempty"`    // number of issues with this value
	Hint     string `json:"hint,omitempty"`
	Color    string `json:"color,omitempty"`
	From     int    `json:"from"`
	To       int    `json:"to"`

	Named bool   `json:"-"` // a name from data, not translated
	alt   string // display name: matched like Text, never shown or inserted
}

type SuggestError struct {
	Pos     int    `json:"pos"`
	Message string `json:"message"`
	Fixes   []Fix  `json:"fixes,omitempty"` // absent when there is no confident fix
	Key     string `json:"-"`
	Args    []any  `json:"-"`
	err     i18n.Localized
}

var HintKeys = func() map[string]string {
	m := map[string]string{}
	for k, v := range i18n.Catalogs[i18n.LangEN] {
		if strings.HasPrefix(k, "hint.") {
			m[v] = k
		}
	}
	return m
}()

func localHint(lang, h string) string {
	if k, ok := HintKeys[h]; ok {
		return i18n.Tr(lang, k)
	}
	return h
}

func (s *Suggestion) Localize(lang string) {
	if s == nil {
		return
	}
	for i := range s.Items {
		it := &s.Items[i]
		switch {
		case it.Category == "issue" || it.Hint == "":
			// issue titles and the empty hint are not translated
		case it.Named:
			if base, ok := strings.CutSuffix(it.Hint, " (archived)"); ok {
				it.Hint = base + " (" + i18n.Tr(lang, "hint.archived") + ")"
			}
		default:
			it.Hint = localHint(lang, it.Hint)
		}
		if it.Kind == "create" && it.Category == "label" {
			it.Text = i18n.Tr(lang, "hint.create_label", strings.TrimSpace(it.Insert))
		}
	}
	s.Error.Localize(lang)
}

func (e *SuggestError) Localize(lang string) {
	switch {
	case e == nil:
	case e.Key != "":
		e.Message = i18n.MsgText(lang, e.Key, e.Args)
	case e.err != nil:
		e.Message = e.err.Text(lang)
	}
}

func suggestErr(pos int, err error) *SuggestError {
	var me *i18n.MsgError
	if errors.As(err, &me) {
		return &SuggestError{Pos: pos, Message: i18n.MsgText(i18n.LangEN, me.Key, me.Args), Key: me.Key, Args: me.Args}
	}
	var l i18n.Localized
	if errors.As(err, &l) {
		return &SuggestError{Pos: pos, Message: err.Error(), err: l}
	}
	return &SuggestError{Pos: pos, Message: err.Error()}
}

type Suggestion struct {
	Query   string        `json:"q"`
	Pos     int           `json:"pos"`
	Context string        `json:"context"`
	Field   string        `json:"field,omitempty"`
	Prefix  string        `json:"prefix"`
	Items   []SuggestItem `json:"items"`
	Error   *SuggestError `json:"error,omitempty"`
}

type sTok struct {
	kind  jqlKind
	s     string
	start int
	end   int
	open  bool // string without a closing quote
}

func (t sTok) is(kw string) bool { return t.kind == jWord && strings.EqualFold(t.s, kw) }

func scanSuggest(rs []rune) []sTok {
	var out []sTok
	for i := 0; i < len(rs); {
		r := rs[i]
		switch {
		case unicode.IsSpace(r):
			i++
		case r == '(':
			out = append(out, sTok{kind: jLP, s: "(", start: i, end: i + 1})
			i++
		case r == ')':
			out = append(out, sTok{kind: jRP, s: ")", start: i, end: i + 1})
			i++
		case r == ',':
			out = append(out, sTok{kind: jComma, s: ",", start: i, end: i + 1})
			i++
		case r == '"' || r == '\'':
			var b strings.Builder
			j := i + 1
			for ; j < len(rs) && rs[j] != r; j++ {
				if rs[j] == '\\' && j+1 < len(rs) {
					j++
				}
				b.WriteRune(rs[j])
			}
			t := sTok{kind: jStr, s: b.String(), start: i, end: j + 1}
			if j >= len(rs) {
				t.end, t.open = len(rs), true
			}
			out = append(out, t)
			i = t.end
		case strings.ContainsRune("=!~<>", r):
			j := i + 1
			if j < len(rs) && (rs[j] == '=' || (r == '!' && rs[j] == '~')) {
				j++
			}
			out = append(out, sTok{kind: jOp, s: string(rs[i:j]), start: i, end: j})
			i = j
		default:
			j := i
			for j < len(rs) && !unicode.IsSpace(rs[j]) && !strings.ContainsRune(`()=!~<>,"'`, rs[j]) {
				j++
			}
			out = append(out, sTok{kind: jWord, s: string(rs[i:j]), start: i, end: j})
			i = j
		}
	}
	return out
}

type sState int

const (
	sField sState = iota
	sOp
	sNotKw
	sIsKw
	sIsNot
	sIsFlag
	sIn
	sFnOpen  // function name, "(" expected
	sFnClose // "(" of a function, ")" expected
	sValue
	sList
	sListAfter
	sAfter
	sOrderBy
	sOrderField
	sOrderDir
)

type sPos struct {
	state      sState
	field      string
	fieldStart int // character where the condition starts
	op         string
	depth      int // open brackets
	afterFn    sState
}

func suggestWalk(toks []sTok) sPos {
	p := sPos{state: sField}
	for i := range toks {
		p.step(toks, i)
	}
	return p
}

// step takes token i; the state before it tells what the token is
func (p *sPos) step(toks []sTok, i int) {
	t := toks[i]
	word := t.kind == jWord || t.kind == jStr
	switch p.state {
	case sField:
		switch {
		case t.kind == jLP:
			p.depth++
		case t.is("not"):
		case t.is("order") && !t.open:
			p.state = sOrderBy
		case t.kind == jWord && strings.EqualFold(t.s, "is:"):
			p.state, p.fieldStart = sIsFlag, t.start
		case t.kind == jWord && strings.HasPrefix(strings.ToLower(t.s), "is:"):
			p.state = sAfter
		case word:
			p.state, p.field, p.fieldStart, p.op = sOp, strings.ToLower(t.s), t.start, ""
		}
	case sOp:
		switch {
		case t.kind == jOp:
			p.state, p.op = sValue, t.s
		case t.is("in"):
			p.state, p.op = sIn, "in"
		case t.is("not"):
			p.state = sNotKw
		case t.is("is"):
			p.state = sIsKw
		default:
			p.state = sField
		}
	case sNotKw:
		if t.is("in") {
			p.state, p.op = sIn, "not in"
		} else {
			p.state = sField
		}
	case sIsKw:
		if t.is("not") {
			p.state = sIsNot
		} else {
			p.state = sAfter
		}
	case sIsNot, sIsFlag:
		p.state = sAfter
	case sIn:
		switch {
		case t.kind == jLP:
			p.state = sList
		case t.kind == jWord && i+1 < len(toks) && toks[i+1].kind == jLP:
			p.state, p.afterFn = sFnOpen, sAfter
		default:
			p.state = sAfter
		}
	case sFnOpen:
		if t.kind == jLP {
			p.state = sFnClose
		} else {
			p.state = p.afterFn
		}
	case sFnClose:
		p.state = p.afterFn
	case sValue:
		if t.kind == jWord && i+1 < len(toks) && toks[i+1].kind == jLP {
			p.state, p.afterFn = sFnOpen, sAfter
		} else if word {
			p.state = sAfter
		}
	case sList:
		switch {
		case t.kind == jRP:
			p.state = sAfter
		case t.kind == jWord && i+1 < len(toks) && toks[i+1].kind == jLP:
			p.state, p.afterFn = sFnOpen, sListAfter
		case word:
			p.state = sListAfter
		}
	case sListAfter:
		switch t.kind {
		case jComma:
			p.state = sList
		case jRP:
			p.state = sAfter
		}
	case sAfter:
		switch {
		case t.is("and"), t.is("or"):
			p.state = sField
		case t.is("order"):
			p.state = sOrderBy
		case t.kind == jRP && p.depth > 0:
			p.depth--
		}
	case sOrderBy:
		if t.is("by") {
			p.state = sOrderField
		}
	case sOrderField:
		if word {
			p.state = sOrderDir
		}
	case sOrderDir:
		if t.kind == jComma {
			p.state = sOrderField
		}
	}
}

type fieldClass int

const (
	fcUnknown fieldClass = iota
	fcEnum               // =, !=, IN, NOT IN, IS EMPTY
	fcEnumNoEmpty
	fcKey
	fcPriority
	fcText
	fcDate
	fcDateEmpty
	FcNumber
	fcBool
	fcCustomText
	fcCustomOrdered
)

type opDef struct{ text, insert, hint string }

var (
	opEq    = opDef{"=", "= ", "equals"}
	opNe    = opDef{"!=", "!= ", "is not"}
	opIn    = opDef{"IN", "IN (", "one of (a, b)"}
	opNotIn = opDef{"NOT IN", "NOT IN (", "none of (a, b)"}
	opHas   = opDef{"~", "~ ", "contains"}
	opNotHs = opDef{"!~", "!~ ", "does not contain"}
	opGt    = opDef{">", "> ", "greater, later, higher"}
	opGe    = opDef{">=", ">= ", "at least"}
	opLt    = opDef{"<", "< ", "less, earlier, lower"}
	opLe    = opDef{"<=", "<= ", "at most"}
	opEmpty = opDef{"IS EMPTY", "IS EMPTY ", "no value"}
	opFull  = opDef{"IS NOT EMPTY", "IS NOT EMPTY ", "has a value"}
)

func opsFor(c fieldClass) []opDef {
	switch c {
	case fcEnum:
		return []opDef{opEq, opNe, opIn, opNotIn, opEmpty, opFull}
	case fcEnumNoEmpty, fcKey:
		return []opDef{opEq, opNe, opIn, opNotIn}
	case fcPriority:
		return []opDef{opEq, opNe, opIn, opNotIn, opGt, opGe, opLt, opLe}
	case fcText:
		return []opDef{opHas, opNotHs}
	case fcDate:
		return []opDef{opGe, opLe, opGt, opLt, opEq, opNe}
	case fcDateEmpty, FcNumber:
		return []opDef{opGe, opLe, opGt, opLt, opEq, opNe, opEmpty, opFull}
	case fcBool:
		return []opDef{opEq, opNe}
	case fcCustomText:
		return []opDef{opEq, opNe, opHas, opNotHs, opIn, opNotIn, opEmpty, opFull}
	case fcCustomOrdered:
		return []opDef{opEq, opNe, opIn, opNotIn, opGe, opLe, opGt, opLt, opEmpty, opFull}
	}
	return nil
}

// a plain word as is, anything else in double quotes
func QuoteJQL(s string) string {
	plain := s != "" && !strings.ContainsAny(s, "()=!~<>,\"' \t\r\n\\")
	if plain {
		switch strings.ToLower(s) {
		case "and", "or", "not", "in", "is", "order", "by", "asc", "desc", "empty", "null":
			plain = false
		}
	}
	if plain {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func PtrCount(n int) *int { return &n }

func (g *Suggester) JQLSuggest(ctx context.Context, q string, pos int) (*Suggestion, error) {
	if len(q) > JqlMaxLen {
		return nil, i18n.Invalid("err.jql.too_long", JqlMaxLen)
	}
	rs := []rune(q)
	if pos < 0 || pos > len(rs) {
		pos = len(rs)
	}
	res := &Suggestion{Query: q, Pos: pos, Items: []SuggestItem{}}

	var err error
	if res.Error, err = g.Explain(ctx, q); err != nil {
		return nil, err
	}

	toks := scanSuggest(rs)
	// A word counts while the cursor is in it or right after it, a string between its quotes.
	var cur *sTok
	for i := range toks {
		t := toks[i]
		switch t.kind {
		case jWord:
			if t.start < pos && pos <= t.end {
				cur = &toks[i]
			}
		case jStr:
			if t.start < pos && (pos < t.end || (t.open && pos <= t.end)) {
				cur = &toks[i]
			}
		}
	}
	// everything that ended before the token under the cursor
	limit := pos
	from, to, prefix := pos, pos, ""
	quoted := false
	if cur != nil {
		limit, from, to = cur.start, cur.start, cur.end
		quoted = cur.kind == jStr
		if quoted {
			prefix = string(rs[cur.start+1 : pos]) // without the opening quote
		} else {
			prefix = string(rs[cur.start:pos])
		}
	}
	var before []sTok
	for _, t := range toks {
		if t.end <= limit {
			before = append(before, t)
		}
	}
	res.Prefix = prefix
	st := suggestWalk(before)
	res.Field = st.field
	defs, err := g.customFields(ctx)
	if err != nil {
		return nil, err
	}
	custom := findCustom(defs, st.field)

	var items []SuggestItem
	switch st.state {
	case sField:
		res.Context = "field"
		if quoted {
			break
		}
		for _, f := range SuggestFields {
			items = append(items, SuggestItem{Text: f.Name, Insert: f.Name + " ", Kind: "field", Hint: f.hint})
		}
		for _, d := range defs {
			items = append(items, SuggestItem{Text: d.Name, Insert: QuoteJQL(d.Name) + " ", Kind: "field", Hint: d.Key, Named: true, alt: d.Key})
		}
		items = append(items, SuggestItem{Text: "is: blocked", Insert: "is: blocked ", Kind: "field", Hint: "Has open blockers"})
		if prefix != "" {
			items = append(items, SuggestItem{Text: "NOT", Insert: "NOT ", Kind: "keyword", Hint: "Negate the next condition"})
		}
	case sOp:
		res.Context = "operator"
		class := classOf(st.field)
		if custom != nil {
			class = customClass(custom.Type)
		}
		for _, o := range opsFor(class) {
			items = append(items, SuggestItem{Text: o.text, Insert: o.insert, Kind: "operator", Hint: o.hint})
		}
		if class == fcUnknown {
			res.Context = "none"
		}
	case sNotKw:
		res.Context = "keyword"
		items = []SuggestItem{{Text: "IN", Insert: "IN (", Kind: "operator", Hint: "none of (a, b)"}}
	case sIsKw:
		res.Context = "keyword"
		items = []SuggestItem{{Text: "EMPTY", Insert: "EMPTY ", Kind: "keyword", Hint: "no value"}, {Text: "NOT EMPTY", Insert: "NOT EMPTY ", Kind: "keyword", Hint: "has a value"}}
	case sIsNot:
		res.Context = "keyword"
		items = []SuggestItem{{Text: "EMPTY", Insert: "EMPTY ", Kind: "keyword", Hint: "has a value"}}
	case sIsFlag:
		res.Context = "value"
		items = []SuggestItem{{Text: "blocked", Insert: "blocked ", Kind: "value", Hint: "Has open blockers"}}
	case sIn:
		res.Context = "value"
		items = append([]SuggestItem{{Text: "(", Insert: "(", Kind: "keyword", Hint: "A list: (a, b)"}}, suggestFuncs(st.field)...)
		if custom != nil && custom.Type == issue.TypeUser {
			items = append(items, userFunc())
		}
	case sValue, sList:
		res.Context = "value"
		if custom != nil {
			items, err = g.suggestCustomValues(ctx, *custom, sepFor(st.state))
		} else {
			items, err = g.suggestValues(ctx, st, sepFor(st.state), queryProjects(toks))
		}
		if err != nil {
			return nil, err
		}
	case sListAfter:
		res.Context = "keyword"
		items = []SuggestItem{{Text: ",", Insert: ", ", Kind: "keyword", Hint: "Next value"}, {Text: ")", Insert: ") ", Kind: "keyword", Hint: "End of the list"}}
	case sAfter:
		res.Context = "keyword"
		items = []SuggestItem{{Text: "AND", Insert: "AND ", Kind: "keyword"}, {Text: "OR", Insert: "OR ", Kind: "keyword"}, {Text: "ORDER BY", Insert: "ORDER BY ", Kind: "keyword", Hint: "Sort the result"}}
		if st.depth > 0 {
			items = append(items, SuggestItem{Text: ")", Insert: ") ", Kind: "keyword", Hint: "Close the group"})
		}
	case sOrderBy:
		res.Context = "order"
		items = []SuggestItem{{Text: "BY", Insert: "BY ", Kind: "keyword"}}
	case sOrderField:
		res.Context = "order"
		for _, n := range strings.Split(JqlOrderNames, ", ") {
			items = append(items, SuggestItem{Text: n, Insert: n + " ", Kind: "field"})
		}
		for _, d := range defs {
			items = append(items, SuggestItem{Text: d.Name, Insert: QuoteJQL(d.Name) + " ", Kind: "field", Hint: d.Key, Named: true, alt: d.Key})
		}
	case sOrderDir:
		res.Context = "order"
		items = []SuggestItem{{Text: "ASC", Insert: "ASC ", Kind: "keyword", Hint: "Ascending"}, {Text: "DESC", Insert: "DESC ", Kind: "keyword", Hint: "Descending"}, {Text: ",", Insert: ", ", Kind: "keyword", Hint: "Another sort key"}}
	default:
		res.Context = "none"
	}
	if res.Context == "" {
		res.Context = "none"
	}

	res.Items = finishSuggest(items, prefix, rs, from, to, st)
	return res, nil
}

// no space is needed before "," or ")"
func sepFor(s sState) string {
	if s == sList {
		return ""
	}
	return " "
}

// Word starts come before substrings; "shortcut" stays last, its place is reserved.
func finishSuggest(items []SuggestItem, prefix string, rs []rune, from, to int, st sPos) []SuggestItem {
	lp := strings.ToLower(prefix)
	var head, tail, shortcut []SuggestItem
	for _, it := range items {
		if it.Kind == "shortcut" {
			if lp == "" || strings.Contains(strings.ToLower(it.Text), lp) {
				shortcut = append(shortcut, it)
			}
			continue
		}
		name := strings.ToLower(it.Text)
		switch {
		case lp == "" || strings.HasPrefix(name, lp) || strings.HasPrefix(strings.ToLower(it.altName()), lp):
			head = append(head, it)
		case strings.Contains(name, lp):
			tail = append(tail, it)
		}
	}
	all := append(head, tail...)
	if limit := SuggestMax - len(shortcut); len(all) > limit {
		all = all[:limit]
	}
	all = append(all, shortcut...)
	for i := range all {
		it := &all[i]
		switch {
		case it.To == -1: // "category = active": from the start of the condition to the end of the token under the cursor
			it.To = to
		case it.From == 0 && it.To == 0:
			it.From, it.To = from, to
		}
		spaceItem(it, rs)
	}
	if all == nil {
		all = []SuggestItem{}
	}
	return all
}

func (it SuggestItem) altName() string {
	if it.Kind == "value" && it.Category == "project" {
		return strings.TrimSuffix(it.Hint, " (archived)")
	}
	if it.alt != "" {
		return it.alt
	}
	return it.Text
}

func assigneeHint(a issue.SuggestAssignee) string {
	switch {
	case a.Name == store.Owner():
		return "owner"
	case a.Human:
		return "person"
	}
	return "agent"
}

// keeps the insert from sticking to a word without doubling spaces
func spaceItem(it *SuggestItem, rs []rune) {
	punct := it.Insert == "(" || strings.HasPrefix(it.Insert, ",") || strings.HasPrefix(it.Insert, ")")
	if it.From > 0 && !punct {
		if p := rs[it.From-1]; !unicode.IsSpace(p) && p != '(' {
			it.Insert = " " + it.Insert
		}
	}
	if it.To < len(rs) && unicode.IsSpace(rs[it.To]) {
		it.Insert = strings.TrimRight(it.Insert, " ")
	}
}

// shift is the number of leading spaces the compiler cut off
func splitJQLError(err error, shift int) *SuggestError {
	var me *i18n.MsgError
	if errors.As(err, &me) && me.Key == "err.jql.pos" && len(me.Args) == 2 {
		pos, ok1 := me.Args[0].(int)
		inner, ok2 := me.Args[1].(*i18n.MsgError)
		if ok1 && ok2 {
			return &SuggestError{Pos: pos + shift, Message: i18n.MsgText(i18n.LangEN, inner.Key, inner.Args), Key: inner.Key, Args: inner.Args}
		}
	}
	return suggestErr(0, err)
}

func funcItem(name, hint string) SuggestItem {
	return SuggestItem{Text: name + "()", Insert: name + "() ", Kind: "function", Hint: hint}
}

func userFunc() SuggestItem { return funcItem("currentUser", "You") }

func dateFuncs() []SuggestItem {
	return []SuggestItem{funcItem("now", "This moment"), funcItem("startOfDay", "Today 00:00"), funcItem("startOfWeek", "Monday 00:00"), funcItem("startOfMonth", "The 1st, 00:00")}
}

func suggestFuncs(field string) []SuggestItem {
	fn := funcItem
	switch classOf(field) {
	case fcDate, fcDateEmpty:
		return dateFuncs()
	}
	switch valuesOf(field) {
	case "assignee":
		return []SuggestItem{userFunc(), fn("agents", "Agents, not people")}
	case "sprint":
		return []SuggestItem{fn("openSprints", "The running sprint"), fn("futureSprints", "Planned sprints"), fn("closedSprints", "Finished sprints")}
	case "version":
		return []SuggestItem{fn("releasedVersions", "Released"), fn("unreleasedVersions", "Not released yet")}
	}
	return nil
}

func (g *Suggester) suggestValues(ctx context.Context, st sPos, sep string, projects []string) ([]SuggestItem, error) {
	val := func(text string, cat string, n int) SuggestItem {
		return SuggestItem{Text: text, Insert: QuoteJQL(text) + sep, Kind: "value", Category: cat, Count: PtrCount(n)}
	}
	var out []SuggestItem
	switch classOf(st.field) {
	case fcDate, fcDateEmpty:
		out = append(out, suggestFuncs(st.field)...)
		for _, r := range [][2]string{{"-1d", "A day ago"}, {"-7d", "A week ago"}, {"-14d", "Two weeks ago"}, {"-30d", "30 days ago"}} {
			out = append(out, SuggestItem{Text: r[0], Insert: r[0] + sep, Kind: "value", Hint: r[1]})
		}
		return out, nil
	case fcBool:
		return []SuggestItem{{Text: "true", Insert: "true" + sep, Kind: "value"}, {Text: "false", Insert: "false" + sep, Kind: "value"}}, nil
	case fcPriority:
		counts, err := g.repo.TaskCounts(ctx, issue.CountByPriority)
		if err != nil {
			return nil, err
		}
		for p := 0; p <= 3; p++ {
			it := val(store.PriorityLabel(p), "priority", counts[strconv.Itoa(p)])
			switch p {
			case 0:
				it.Hint = "Highest"
			case 3:
				it.Hint = "Lowest"
			}
			out = append(out, it)
		}
		return out, nil
	}
	switch valuesOf(st.field) {
	case "status":
		return g.suggestStatuses(ctx, st, sep, projects, false)
	case "checklist":
		return []SuggestItem{
			{Text: "met", Insert: "met" + sep, Kind: "value", Hint: "All required items are checked"},
			{Text: "unmet", Insert: "unmet" + sep, Kind: "value", Hint: "The list is on and a required item is open"},
		}, nil
	case "project":
		ps, err := g.repo.Projects(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range ps {
			it := val(p.Key, "project", p.Tasks)
			it.Hint, it.Color, it.Named = p.Name, p.Color, true
			if p.Archived {
				it.Hint += " (archived)"
			}
			out = append(out, it)
		}
		return out, nil
	case "label":
		ls, err := g.repo.Labels(ctx, true)
		if err != nil {
			return nil, err
		}
		for _, l := range ls {
			it := val(l.Key, "label", l.Tasks)
			it.Color = l.Color
			out = append(out, it)
		}
		return out, nil
	case "assignee":
		out = append(out, suggestFuncs(st.field)...)
		as, err := g.repo.Assignees(ctx, true)
		if err != nil {
			return nil, err
		}
		for _, a := range as {
			it := val(a.Name, "assignee", a.Tasks)
			it.Hint, it.alt = assigneeHint(a), a.Display
			if fieldByName[st.field].Key != "assignee" {
				it.Count = nil // the counts are of assigned issues
			}
			out = append(out, it)
		}
		return out, nil
	case "sprint":
		out = append(out, suggestFuncs(st.field)...)
		out = append(out, SuggestItem{Text: "next", Insert: "next" + sep, Kind: "value", Hint: "The next sprint, created or not"})
		ss, err := g.repo.Sprints(ctx)
		if err != nil {
			return nil, err
		}
		for _, sp := range ss {
			it := val(sp.Name, "sprint", sp.Tasks)
			it.Hint = sp.State
			out = append(out, it)
		}
		return out, nil
	case "version":
		out = append(out, suggestFuncs(st.field)...)
		vs, err := g.repo.Versions(ctx)
		if err != nil {
			return nil, err
		}
		for _, v := range vs {
			it := val(v.Name, "release", v.Tasks)
			it.Hint = v.Status + " · " + v.Projects
			out = append(out, it)
		}
		return out, nil
	case "type":
		counts, err := g.repo.TaskCounts(ctx, issue.CountByType)
		if err != nil {
			return nil, err
		}
		types, err := g.repo.Types(ctx)
		if err != nil {
			return nil, err
		}
		for _, t := range types {
			it := val(t.Key, "type", counts[t.Key])
			it.Hint = t.Name(i18n.LangOfCtx(ctx))
			it.Named, it.alt = true, it.Hint
			out = append(out, it)
		}
		return out, nil
	case "category":
		counts, err := g.repo.TaskCounts(ctx, issue.CountByCategory)
		if err != nil {
			return nil, err
		}
		for _, c := range workflow.Categories {
			out = append(out, val(c.Key, "category", counts[c.Key]))
		}
		return out, nil
	case "epic", "issue":
		is, err := g.repo.Issues(ctx, valuesOf(st.field) == "epic")
		if err != nil {
			return nil, err
		}
		for _, i := range is {
			out = append(out, SuggestItem{Text: i.Key, Insert: QuoteJQL(i.Key) + sep, Kind: "value", Category: "issue", Hint: i.Title})
		}
		return out, nil
	}
	return nil, nil
}

// ChosenProjects are the projects a query is narrowed to; none when it names none or OR and NOT may widen it.
func ChosenProjects(q string) []string {
	toks := scanSuggest([]rune(q))
	if slices.ContainsFunc(toks, func(t sTok) bool { return t.is("or") || t.is("not") }) {
		return nil
	}
	return queryProjects(toks)
}

func queryProjects(toks []sTok) []string {
	var out []string
	for i := 0; i+2 < len(toks); i++ {
		if !toks[i].is("project") || (i > 0 && toks[i-1].is("not")) {
			continue
		}
		switch {
		case toks[i+1].kind == jOp && toks[i+1].s == "=":
			out = append(out, toks[i+2].s)
		case toks[i+1].is("in") && toks[i+2].kind == jLP:
			for j := i + 3; j < len(toks) && toks[j].kind != jRP; j++ {
				if toks[j].kind == jWord || toks[j].kind == jStr {
					out = append(out, toks[j].s)
				}
			}
		}
	}
	return out
}

// Without project, a key shared by two processes would show the label of the first by id.
// fallback: the project of the query is not found.
func (g *Suggester) suggestStatuses(ctx context.Context, st sPos, sep string, projects []string, fallback bool) ([]SuggestItem, error) {
	counts, err := g.repo.TaskCounts(ctx, issue.CountByStatusID)
	if err != nil {
		return nil, err
	}
	sts, err := g.repo.Statuses(ctx, projects)
	if err != nil {
		return nil, err
	}
	seen := map[string]int{}
	var out []SuggestItem
	for _, r := range sts {
		n := counts[strconv.FormatInt(r.ID, 10)]
		id := r.Key
		if !fallback {
			id += "\x00" + r.Label
		}
		if i, ok := seen[id]; ok {
			*out[i].Count += n
			if !strings.Contains(out[i].Hint, r.Workflow) {
				out[i].Hint += ", " + r.Workflow
			}
			continue
		}
		seen[id] = len(out)
		out = append(out, SuggestItem{Text: r.Label, Insert: QuoteJQL(r.Label) + sep, Kind: "value", Category: r.Category, Count: PtrCount(n), Color: r.Color, Hint: r.Workflow, Named: true})
	}
	if len(out) == 0 && len(projects) > 0 { // the project is missing or not typed in full
		return g.suggestStatuses(ctx, st, sep, nil, true)
	}
	op := "="
	if st.op == "!=" || st.op == "not in" {
		op = "!="
	}
	short := "category " + op + " active"
	out = append(out, SuggestItem{Text: short, Insert: short + " ", Kind: "shortcut", Hint: "Every «in work» state", From: st.fieldStart, To: -1})
	return out, nil
}
