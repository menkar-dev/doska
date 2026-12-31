package jql

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Значения идут параметрами, имена полей и сортировок — только из белого списка ниже.

const JqlMaxLen = 2000

const (
	jqlMaxDepth   = 50
	jqlMaxClauses = 100
)

type jqlKind int

const (
	jWord jqlKind = iota
	jStr
	jOp
	jLP
	jRP
	jComma
	jEOF
)

type jqlTok struct {
	kind jqlKind
	S    string `json:"-"`
	pos  int    // позиция в символах, с 1
	end  int    // индекс символа после токена, с 0: срез — rs[pos-1:end]
}

func (t jqlTok) is(kw string) bool { return t.kind == jWord && strings.EqualFold(t.S, kw) }

func (t jqlTok) show() any {
	switch t.kind {
	case jEOF:
		return i18n.Key("err.jql.eoq")
	case jStr:
		return strconv.Quote(t.S)
	}
	return "«" + t.S + "»"
}

func jqlErr(pos int, key string, a ...any) error {
	return i18n.Invalid("err.jql.pos", pos, &i18n.MsgError{Key: key, Args: a})
}

func LexJQL(src string) ([]jqlTok, error) {
	var out []jqlTok
	rs := []rune(src)
	for i := 0; i < len(rs); {
		r := rs[i]
		pos := i + 1
		switch {
		case unicode.IsSpace(r):
			i++
		case r == '(':
			out = append(out, jqlTok{jLP, "(", pos, i + 1})
			i++
		case r == ')':
			out = append(out, jqlTok{jRP, ")", pos, i + 1})
			i++
		case r == ',':
			out = append(out, jqlTok{jComma, ",", pos, i + 1})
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
			if j >= len(rs) {
				return nil, jqlErr(pos, "err.jql.string_unclosed", r)
			}
			out = append(out, jqlTok{jStr, b.String(), pos, j + 1})
			i = j + 1
		case strings.ContainsRune("=!~<>", r):
			op := string(r)
			if i+1 < len(rs) && (rs[i+1] == '=' || (r == '!' && rs[i+1] == '~')) {
				op += string(rs[i+1])
			}
			switch op {
			case "=", "!=", "~", "!~", ">", ">=", "<", "<=":
			default:
				return nil, jqlErr(pos, "err.jql.operator", op)
			}
			out = append(out, jqlTok{jOp, op, pos, i + utf8.RuneCountInString(op)})
			i += utf8.RuneCountInString(op)
		default:
			j := i
			for j < len(rs) && !unicode.IsSpace(rs[j]) && !strings.ContainsRune(`()=!~<>,"'`, rs[j]) {
				j++
			}
			out = append(out, jqlTok{jWord, string(rs[i:j]), pos, j})
			i = j
		}
	}
	return append(out, jqlTok{jEOF, "", len(rs) + 1, len(rs)}), nil
}

type jqlVal struct {
	s      string
	quoted bool
	given  bool // came for a question mark
	fn     bool
	pos    int
	end    int // как у jqlTok.end
}

type jqlParser struct {
	toks    []jqlTok
	i       int
	c       *jqlCompiler
	depth   int // вложенность NOT и скобок
	clauses int
}

func (p *jqlParser) enter(t jqlTok) error {
	p.depth++
	if p.depth > jqlMaxDepth {
		return jqlErr(t.pos, "err.jql.too_deep", jqlMaxDepth)
	}
	return nil
}

func (p *jqlParser) peek() jqlTok { return p.toks[p.i] }

func (p *jqlParser) next() jqlTok { t := p.toks[p.i]; p.i++; return t }

func init() { store.CompileJQL = CompileJQL }

func CompileJQL(ctx context.Context, q store.Querier, src string, now time.Time) (*store.JQLQuery, error) {
	return compileJQL(ctx, q, src, now, nil)
}

func compileJQL(ctx context.Context, q store.Querier, src string, now time.Time, rw *statusRewrite) (*store.JQLQuery, error) {
	return (&jqlCompiler{q: q, now: now, rw: rw}).compile(ctx, src)
}

func (c *jqlCompiler) compile(ctx context.Context, src string) (*store.JQLQuery, error) {
	src = strings.TrimSpace(src)
	if len(src) > JqlMaxLen {
		return nil, i18n.Invalid("err.jql.too_long", JqlMaxLen)
	}
	toks, err := LexJQL(src)
	if err != nil {
		return nil, err
	}
	p := &jqlParser{toks: toks, c: c}
	out := &store.JQLQuery{}
	if !p.peek().is("order") && p.peek().kind != jEOF {
		cond, args, err := p.orExpr(ctx)
		if err != nil {
			return nil, err
		}
		out.Where, out.Args = cond, args
	}
	if p.peek().is("order") {
		p.next()
		if t := p.next(); !t.is("by") {
			return nil, jqlErr(t.pos, "err.jql.expected_by", t.show())
		}
		var items []string
		for {
			t := p.next()
			if t.kind != jWord && t.kind != jStr {
				return nil, jqlErr(t.pos, "err.jql.expected_sort_field", JqlOrderNames, t.show())
			}
			col, ok := JqlOrder[strings.ToLower(t.S)]
			if !ok {
				d, err := c.custom(ctx, t)
				if err != nil {
					return nil, err
				}
				if d != nil {
					c.storeKey(t, d)
					col, ok = customOrder(*d), true
				}
			}
			if !ok {
				return nil, jqlErr(t.pos, "err.jql.no_sort", t.S, JqlOrderNames)
			}
			dir := ""
			if n := p.peek(); n.is("asc") || n.is("desc") {
				p.next()
				if n.is("desc") {
					dir = " DESC"
				}
			}
			for _, part := range col {
				switch {
				case part.nullFlag:
					items = append(items, part.expr) // пустые — в конце при любом направлении
				case part.text:
					items = append(items, part.expr+` COLLATE "C"`+dir)
				default:
					items = append(items, part.expr+dir)
				}
			}
			if p.peek().kind != jComma {
				break
			}
			p.next()
		}
		out.Order = " ORDER BY " + strings.Join(items, ", ") + ", t.id"
	}
	if t := p.peek(); t.kind != jEOF {
		return nil, jqlErr(t.pos, "err.jql.unexpected", t.show())
	}
	out.Projects = c.projects
	return out, nil
}

func (p *jqlParser) orExpr(ctx context.Context) (string, []any, error) {
	cond, args, err := p.andExpr(ctx)
	if err != nil {
		return "", nil, err
	}
	for p.peek().is("or") {
		p.next()
		c2, a2, err := p.andExpr(ctx)
		if err != nil {
			return "", nil, err
		}
		cond, args = "("+cond+" OR "+c2+")", append(args, a2...)
	}
	return cond, args, nil
}

func (p *jqlParser) andExpr(ctx context.Context) (string, []any, error) {
	cond, args, err := p.notExpr(ctx)
	if err != nil {
		return "", nil, err
	}
	for p.peek().is("and") {
		p.next()
		c2, a2, err := p.notExpr(ctx)
		if err != nil {
			return "", nil, err
		}
		cond, args = "("+cond+" AND "+c2+")", append(args, a2...)
	}
	return cond, args, nil
}

func (p *jqlParser) notExpr(ctx context.Context) (string, []any, error) {
	if p.peek().is("not") {
		if err := p.enter(p.next()); err != nil {
			return "", nil, err
		}
		p.c.neg++
		defer func() { p.depth--; p.c.neg-- }()
		cond, args, err := p.notExpr(ctx)
		return jqlNot(cond), args, err
	}
	if p.peek().kind == jLP {
		open := p.next()
		if err := p.enter(open); err != nil {
			return "", nil, err
		}
		defer func() { p.depth-- }()
		cond, args, err := p.orExpr(ctx)
		if err != nil {
			return "", nil, err
		}
		if t := p.next(); t.kind != jRP {
			return "", nil, jqlErr(t.pos, "err.jql.paren_unclosed", open.pos, t.show())
		}
		return cond, args, nil
	}
	return p.clause(ctx)
}

// NULL считается «нет»: иначе NOT NULL выкинуло бы задачу из обеих половин.
func jqlNot(cond string) string { return "NOT COALESCE((" + cond + "), false)" }

func (p *jqlParser) clause(ctx context.Context) (string, []any, error) {
	ft := p.next()
	if p.clauses++; p.clauses > jqlMaxClauses {
		return "", nil, jqlErr(ft.pos, "err.jql.too_many_clauses", jqlMaxClauses)
	}
	if ft.kind != jWord && ft.kind != jStr {
		return "", nil, jqlErr(ft.pos, "err.jql.expected_field", JqlFieldNames, ft.show())
	}
	// is: blocked / is:blocked
	if low := strings.ToLower(ft.S); low == "is:" || strings.HasPrefix(low, "is:") {
		val := ft.S[3:]
		pos := ft.pos
		if val == "" {
			n := p.next()
			if n.kind != jWord && n.kind != jStr {
				return "", nil, jqlErr(n.pos, "err.jql.expected_flag", jqlFlagNames, n.show())
			}
			val, pos = n.S, n.pos
		}
		if !strings.EqualFold(val, "blocked") {
			return "", nil, jqlErr(pos, "err.jql.no_flag", val, jqlFlagNames)
		}
		if p.c.rule != nil {
			return p.c.rule.apply(ctx, p.c, "blocked", "=", []jqlVal{{s: "true", pos: pos}}, pos)
		}
		return store.OpenBlockerSQL, nil, nil
	}
	field, ok := JqlFields[strings.ToLower(ft.S)]
	if !ok {
		d, err := p.c.custom(ctx, ft)
		if err != nil {
			return "", nil, err
		}
		if d != nil {
			p.c.storeKey(ft, d)
			field, ok = customFilter(*d), true
		}
	}
	if !ok {
		return "", nil, jqlErr(ft.pos, "err.jql.no_field", ft.S, JqlFieldNames)
	}
	var op string
	t := p.next()
	switch {
	case t.kind == jOp:
		op = t.S
	case t.is("in"):
		op = "in"
	case t.is("not"):
		if n := p.next(); n.is("in") {
			op = "not in"
		} else {
			return "", nil, jqlErr(n.pos, "err.jql.expected_in", n.show())
		}
	case t.is("is"):
		neg := false
		if p.peek().is("not") {
			p.next()
			neg = true
		}
		if n := p.next(); !n.is("empty") && !n.is("null") {
			return "", nil, jqlErr(n.pos, "err.jql.expected_empty", n.show())
		}
		op = "empty"
		if neg {
			op = "not empty"
		}
	default:
		return "", nil, jqlErr(t.pos, "err.jql.expected_operator", ft.S, t.show())
	}
	var vals []jqlVal
	switch op {
	case "empty", "not empty":
	case "in", "not in":
		// "assignee in agents" (and creator) is the one function written without brackets
		if n := p.peek(); valuesOf(strings.ToLower(ft.S)) == "assignee" && n.kind == jWord && strings.EqualFold(n.S, "agents") && p.toks[p.i+1].kind != jLP {
			p.next()
			vals = append(vals, jqlVal{s: "agents", fn: true, pos: n.pos, end: n.end})
			break
		}
		// IN openSprints() — функция вместо списка
		if n := p.peek(); n.kind == jWord && p.toks[p.i+1].kind == jLP && p.toks[p.i+2].kind == jRP {
			v, err := p.value()
			if err != nil {
				return "", nil, err
			}
			vals = append(vals, v)
			break
		}
		if n := p.next(); n.kind != jLP {
			return "", nil, jqlErr(n.pos, "err.jql.expected_list", n.show())
		}
		for {
			v, err := p.value()
			if err != nil {
				return "", nil, err
			}
			vals = append(vals, v)
			if len(vals) > 100 {
				return "", nil, jqlErr(v.pos, "err.jql.in_too_many")
			}
			n := p.next()
			if n.kind == jRP {
				break
			}
			if n.kind != jComma {
				return "", nil, jqlErr(n.pos, "err.jql.expected_comma", n.show())
			}
		}
	default:
		v, err := p.value()
		if err != nil {
			return "", nil, err
		}
		if !v.quoted && !v.fn && (strings.EqualFold(v.s, "empty") || strings.EqualFold(v.s, "null")) {
			switch op {
			case "=":
				op = "empty"
			case "!=":
				op = "not empty"
			default:
				return "", nil, jqlErr(v.pos, "err.jql.empty_compare")
			}
		} else {
			vals = []jqlVal{v}
		}
	}
	p.c.op = t
	if p.c.rule != nil {
		return p.c.rule.apply(ctx, p.c, ft.S, op, vals, ft.pos)
	}
	return field(ctx, p.c, ft.S, op, vals, ft.pos)
}

func (p *jqlParser) value() (jqlVal, error) {
	t := p.next()
	switch t.kind {
	case jStr:
		return jqlVal{s: t.S, quoted: true, pos: t.pos, end: t.end}, nil
	case jWord:
		if t.S == "?" && p.c.rule != nil {
			return p.c.rule.next(t)
		}
		if p.peek().kind == jLP {
			p.next()
			if n := p.next(); n.kind != jRP {
				return jqlVal{}, jqlErr(n.pos, "err.jql.func_no_args", t.S, n.show())
			}
			return jqlVal{s: strings.ToLower(t.S), fn: true, pos: t.pos, end: t.end}, nil
		}
		if strings.EqualFold(t.S, "and") || strings.EqualFold(t.S, "or") || strings.EqualFold(t.S, "order") {
			return jqlVal{}, jqlErr(t.pos, "err.jql.expected_value_quoted", t.show())
		}
		return jqlVal{s: t.S, pos: t.pos, end: t.end}, nil
	}
	return jqlVal{}, jqlErr(t.pos, "err.jql.expected_value", t.show())
}

type jqlCompiler struct {
	q        store.Querier
	now      time.Time
	projects bool
	neg      int // сколько NOT над текущим условием
	// op: =/!= с несколькими значениями при показе превращается в in/not in.
	rw *statusRewrite
	op jqlTok
	// rule: the query is of a rule of an extension.
	rule *ruleQuery
	// the definitions of the custom fields, read on the first name that is not a system one
	defs   []issue.FieldDef
	loaded bool
}

// types is the dictionary; without a database (a made-up board of a rule trial) it is the standard one.
func (c *jqlCompiler) types(ctx context.Context) (issue.Types, error) {
	if c.q == nil {
		return issue.StandardTypes, nil
	}
	return store.ReadTypes(ctx, c.q)
}

func (c *jqlCompiler) note(fn func(*store.JQLFacts)) {
	if c.rw != nil {
		fn(&c.rw.facts)
	}
}

type jqlFieldFn func(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error)

// признаки после is:
const jqlFlagNames = "is: blocked"

// nullFlag идёт первым без направления: пустые в конце при любом направлении; text сравнивается побайтово.
type jqlOrderTerm struct {
	expr           string
	text, nullFlag bool
}

func eqOnly(name, op string, pos int) error {
	switch op {
	case "=", "!=", "in", "not in", "empty", "not empty":
		return nil
	}
	return jqlErr(pos, "err.jql.field_ops_eq", name, op)
}

func anyOf(op string, vals []jqlVal, one func(v jqlVal) (string, []any, error)) (string, []any, error) {
	var conds []string
	var args []any
	for _, v := range vals {
		c, a, err := one(v)
		if err != nil {
			return "", nil, err
		}
		conds = append(conds, c)
		args = append(args, a...)
	}
	cond := "(" + strings.Join(conds, " OR ") + ")"
	if op == "!=" || op == "not in" {
		cond = jqlNot(cond)
	}
	return cond, args, nil
}

func emptyCond(op, isEmpty string) string {
	if op == "empty" {
		return "(" + isEmpty + ")"
	}
	return jqlNot(isEmpty)
}

func jqlProject(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil {
		return "", nil, err
	}
	// Архивные проекты открывает только положительное упоминание project.
	c.projects = c.projects || (c.neg%2 == 0 && (op == "=" || op == "in"))
	if op == "empty" || op == "not empty" {
		return emptyCond(op, "COALESCE(t.project, '') = ''"), nil, nil
	}
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		key, err := store.ProjectKeyByRef(ctx, c.q, v.s)
		if err != nil {
			return "", nil, jqlErr(v.pos, "err.jql.no_project", v.s, store.ProjectKeysHint(ctx, c.q))
		}
		return "t.project = ?", []any{key}, nil
	})
}

func jqlStatus(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil {
		return "", nil, err
	}
	if op == "empty" || op == "not empty" {
		return "", nil, jqlErr(pos, "err.jql.status_empty")
	}
	if err := c.narrowStatuses(ctx, vals); err != nil {
		return "", nil, err
	}
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		if v.isStatusID() {
			return c.statusByID(ctx, op, v)
		}
		found, wide := store.StatusesByName(ctx, c.q, v.s)
		// Статуса blocked больше нет: старые фильтры читаются как «есть открытые блокеры». Статус с таким именем, заведённый на доске, имеет приоритет.
		if len(found) == 0 && !v.fn && strings.EqualFold(v.s, store.LegacyBlockedKey) {
			return store.OpenBlockerSQL, nil, nil
		}
		if len(found) == 0 {
			return "", nil, jqlErr(v.pos, "err.jql.status_unknown", v.s,
				store.StatusKeysHint(ctx, c.q))
		}
		if c.rw != nil && c.rw.toID {
			ids := make([]int64, len(found))
			for i, st := range found {
				ids[i] = st.ID
			}
			c.noteStatusIDs(v, ids, !wide)
		}
		cond, args := statusCond(found, wide)
		return cond, args, nil
	})
}

// By key a process added later is found too; by number when a key means different names in different processes.
func statusCond(found []issue.Status, wide bool) (string, []any) {
	col, args := "st.status_id", []any{}
	if wide {
		col = "st.status_key"
	}
	seen := map[string]bool{}
	for _, st := range found {
		switch {
		case !wide:
			args = append(args, st.ID)
		case !seen[st.Key]:
			seen[st.Key] = true
			args = append(args, st.Key)
		}
	}
	return col + " IN (" + strings.TrimSuffix(strings.Repeat("?,", len(args)), ",") + ")", args
}

// Исчезнувший статус не ломает запрос; отказ только при сохранении, когда нет ни одного из номеров.
func (c *jqlCompiler) statusByID(ctx context.Context, op string, v jqlVal) (string, []any, error) {
	if c.rw != nil && c.rw.sight != nil {
		return "true", nil, nil // разобрал narrowStatuses, условие не выполняется
	}
	ids, exact := statusLitIDs(v.s)
	var keys []string
	var live []int64
	seen := map[string]bool{}
	for _, id := range ids {
		st, ok := store.StatusByID(ctx, c.q, id)
		if !ok {
			continue
		}
		live = append(live, id)
		if !seen[st.Key] {
			seen[st.Key] = true
			keys = append(keys, st.Key)
		}
	}
	if c.rw != nil {
		if c.rw.toID && len(keys) == 0 {
			return "", nil, jqlErr(v.pos, "err.jql.status_unknown", v.s, store.StatusKeysHint(ctx, c.q))
		}
		// Чужой номер рядом с видимым не сохраняется: при показе он назвал бы ключ.
		if c.rw.toID && len(live) < len(ids) && !issue.SeesAll(ctx) {
			c.rw.edits = append(c.rw.edits, edit{v.pos - 1, v.end, statusLit(live, exact)})
		}
	}
	if exact && len(live) > 0 {
		found, wide := store.SameNamedStatuses(ctx, c.q, live)
		if c.rw != nil && !c.rw.toID {
			c.noteStatusNames(op, v, statusNames(found, wide))
		}
		cond, args := statusCond(found, wide)
		return cond, args, nil
	}
	if c.rw != nil && !c.rw.toID {
		c.noteStatusNames(op, v, keys)
	}
	// Ищется по ключу во всех процессах: новый процесс с тем же ключом попадает в выдачу. Без живых номеров — по номерам, чтобы запрос не упал.
	col, vals := "st.status_id", make([]any, len(ids))
	for i, id := range ids {
		vals[i] = id
	}
	if len(keys) > 0 {
		col, vals = "st.status_key", make([]any, len(keys))
		for i, k := range keys {
			vals[i] = k
		}
	}
	return col + " IN (" + strings.TrimSuffix(strings.Repeat("?,", len(vals)), ",") + ")", vals, nil
}

func jqlCategory(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil || op == "empty" || op == "not empty" {
		if err == nil {
			err = jqlErr(pos, "err.jql.category_empty")
		}
		return "", nil, err
	}
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		k := strings.ToLower(v.s)
		for _, cat := range []string{"backlog", "active", "waiting", "done", "cancelled"} {
			for _, l := range i18n.Langs { // подпись категории на любом языке каталога
				if strings.EqualFold(i18n.Tr(l, "cat."+cat), v.s) {
					k = cat
				}
			}
		}
		if !workflow.ValidCategory(k) {
			return "", nil, jqlErr(v.pos, "err.jql.category", v.s)
		}
		return "st.category = ?", []any{k}, nil
	})
}

func jqlType(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil || op == "empty" || op == "not empty" {
		if err == nil {
			err = jqlErr(pos, "err.jql.type_empty")
		}
		return "", nil, err
	}
	var types issue.Types
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		if key, ok := issue.StandardKey(v.s); ok {
			return "t.type = ?", []any{key}, nil
		}
		if types == nil {
			var err error
			if types, err = c.types(ctx); err != nil {
				return "", nil, err
			}
		}
		t, err := types.Norm(v.s)
		if err != nil {
			return "", nil, jqlErr(v.pos, "err.jql.type", v.s, strings.Join(types.Keys(), ", "))
		}
		return "t.type = ?", []any{t}, nil
	})
}

func jqlLabel(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil {
		return "", nil, err
	}
	if op == "empty" || op == "not empty" {
		return emptyCond(op, "NOT EXISTS (SELECT 1 FROM task_tags g WHERE g.task_id = t.id)"), nil, nil
	}
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		return "EXISTS (SELECT 1 FROM task_tags g WHERE g.task_id = t.id AND g.tag = ?)",
			[]any{strings.ToLower(strings.TrimPrefix(strings.TrimSpace(v.s), "#"))}, nil
	})
}

func jqlAssignee(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil {
		return "", nil, err
	}
	if op == "empty" || op == "not empty" {
		return emptyCond(op, "t.assignee = ''"), nil, nil
	}
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		if v.fn && v.s == "agents" {
			return store.AgentsSQL, []any{store.Owner()}, nil
		}
		if v.fn && v.s != "currentuser" {
			return "", nil, jqlErr(v.pos, "err.jql.assignee_func", v.s, "assignee")
		}
		// "!= owner" is a keyword, not a name someone typed
		if !v.fn && !(op == "!=" && strings.EqualFold(v.s, "owner")) {
			c.note(func(f *store.JQLFacts) { f.Free = true })
		}
		if v.fn || v.isMe() {
			cond, arg := store.MineSQL(ctx)
			return cond, []any{arg}, nil
		}
		return "t.assignee = ?", []any{v.person()}, nil
	})
}

func jqlCreator(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil {
		return "", nil, err
	}
	if op == "empty" || op == "not empty" {
		return emptyCond(op, "t.author_id IS NULL"), nil, nil
	}
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		if v.fn && v.s == "agents" {
			return store.AgentCreatedSQL, nil, nil
		}
		if v.fn && v.s != "currentuser" {
			return "", nil, jqlErr(v.pos, "err.jql.assignee_func", v.s, name)
		}
		if !v.fn && !(op == "!=" && strings.EqualFold(v.s, "owner")) {
			c.note(func(f *store.JQLFacts) { f.Free = true })
		}
		if v.fn || v.isMe() {
			cond, arg := store.MyCreatedSQL(ctx)
			return cond, []any{arg}, nil
		}
		return store.CreatedBySQL, []any{v.person()}, nil
	})
}

func jqlPriority(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	switch op {
	case "empty", "not empty", "~", "!~":
		return "", nil, jqlErr(pos, "err.jql.priority_ops")
	}
	parse := func(v jqlVal) (int, error) {
		n, err := issue.ParsePriority(v.s)
		if err != nil {
			return 0, jqlErr(v.pos, "err.jql.priority", v.s)
		}
		return n, nil
	}
	if op == ">" || op == ">=" || op == "<" || op == "<=" {
		// «priority > P2» — выше, то есть P0/P1: число меньше.
		n, err := parse(vals[0])
		if err != nil {
			return "", nil, err
		}
		flip := map[string]string{">": "<", ">=": "<=", "<": ">", "<=": ">="}
		return "t.priority " + flip[op] + " ?", []any{n}, nil
	}
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		n, err := parse(v)
		return "t.priority = ?", []any{n}, err
	})
}

func jqlSprint(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil {
		return "", nil, err
	}
	if op == "empty" || op == "not empty" {
		return emptyCond(op, "sp.id IS NULL"), nil, nil
	}
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		switch {
		case v.fn && v.s == "opensprints", !v.quoted && strings.EqualFold(v.s, "active"):
			return "sp.state = 'active'", nil, nil
		case v.fn && v.s == "futuresprints":
			return "sp.state = 'planned'", nil, nil
		case v.fn && v.s == "closedsprints":
			return "t.id IN (SELECT task_id FROM sprint_tasks)", nil, nil
		case v.fn:
			return "", nil, jqlErr(v.pos, "err.jql.sprint_func", v.s)
		case !v.quoted && strings.EqualFold(v.s, "next"):
			var id int64
			if c.q != nil {
				var err error
				if id, _, err = store.NextPlannedID(ctx, c.q); err != nil {
					return "", nil, err
				}
			}
			return store.NextSprintSQL, []any{id}, nil
		}
		if n, err := strconv.ParseInt(strings.TrimPrefix(v.s, "#"), 10, 64); err == nil && !v.quoted {
			return "(sp.id = ? OR t.id IN (SELECT task_id FROM sprint_tasks WHERE sprint_id = ?))", []any{n, n}, nil
		}
		return `(sp.name = ? OR t.id IN (SELECT m.task_id FROM sprint_tasks m JOIN sprints x ON x.id = m.sprint_id
			WHERE x.name = ?))`, []any{v.s, v.s}, nil
	})
}

// Подзапрос не зависит от строки; задач без спринтов в нём нет, поэтому условие, которому отвечает и ноль, ищется от обратного.
func jqlSprintCount(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := cmpOp(name, op, pos); err != nil {
		return "", nil, err
	}
	const sets = `(SELECT x.task_id FROM (SELECT task_id, sprint_id FROM sprint_tasks
		UNION SELECT id, sprint FROM tasks WHERE sprint IN (SELECT id FROM sprints)) x GROUP BY x.task_id HAVING COUNT(*) `
	var n int64
	switch op {
	case "empty":
		op = "="
	case "not empty":
		op = ">"
	default:
		var err error
		if n, err = strconv.ParseInt(vals[0].s, 10, 32); err != nil {
			return "", nil, jqlErr(vals[0].pos, "err.jql.sprint_count", vals[0].s)
		}
	}
	switch zero := map[string]bool{"=": n == 0, "!=": n != 0, ">": 0 > n, ">=": 0 >= n, "<": 0 < n, "<=": 0 <= n}[op]; {
	case zero:
		inverse := map[string]string{"=": "!=", "!=": "=", ">": "<=", ">=": "<", "<": ">=", "<=": ">"}[op]
		return "t.id NOT IN " + sets + inverse + " ?)", []any{n}, nil
	default:
		return "t.id IN " + sets + op + " ?)", []any{n}, nil
	}
}

func jqlFixVersion(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil {
		return "", nil, err
	}
	if op == "empty" || op == "not empty" {
		return emptyCond(op, "t.fix_version IS NULL"), nil, nil
	}
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		switch {
		case v.fn && v.s == "releasedversions":
			return "fv.status = 'released'", nil, nil
		case v.fn && v.s == "unreleasedversions":
			return "fv.status = 'unreleased'", nil, nil
		case v.fn:
			return "", nil, jqlErr(v.pos, "err.jql.version_func", v.s)
		}
		if n, err := strconv.ParseInt(strings.TrimPrefix(v.s, "#"), 10, 64); err == nil && !v.quoted {
			c.note(func(f *store.JQLFacts) { f.VersionIDs = append(f.VersionIDs, n) })
			return "t.fix_version = ?", []any{n}, nil
		}
		c.note(func(f *store.JQLFacts) { f.Versions = append(f.Versions, v.s) })
		return "fv.name = ?", []any{v.s}, nil
	})
}

func jqlText(col string) jqlFieldFn {
	return func(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
		if op != "~" && op != "!~" {
			return "", nil, jqlErr(pos, "err.jql.text_ops", name)
		}
		v := strings.ToLower(strings.TrimSpace(vals[0].s))
		if v == "" {
			return "", nil, jqlErr(vals[0].pos, "err.jql.empty_search")
		}
		c.note(func(f *store.JQLFacts) { f.Free = true })
		cond, args := store.TextMatch(col, v)
		if op == "!~" {
			cond = jqlNot(cond)
		}
		return cond, args, nil
	}
}

// YYYY-MM-DD[ HH:MM], -7d/-2w/-3h/-30m или now(), startOfDay/Week/Month(); dayOnly — дата без времени.
func (c *jqlCompiler) when(v jqlVal) (t time.Time, dayOnly bool, err error) {
	now := c.now
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	if v.fn {
		switch v.s {
		case "now":
			return now, false, nil
		case "startofday":
			return day, false, nil
		case "startofweek":
			wd := (int(day.Weekday()) + 6) % 7 // понедельник — первый
			return day.AddDate(0, 0, -wd), false, nil
		case "startofmonth":
			return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()), false, nil
		}
		return t, false, jqlErr(v.pos, "err.jql.date_func", v.s)
	}
	s := strings.TrimSpace(v.s)
	if d, err := time.ParseInLocation(store.DateLayout, s, now.Location()); err == nil {
		return d, true, nil
	}
	if d, err := time.ParseInLocation("2006-01-02 15:04", s, now.Location()); err == nil {
		return d, false, nil
	}
	if len(s) >= 2 && (s[0] == '-' || s[0] == '+') {
		n, err := strconv.Atoi(s[1 : len(s)-1])
		if err == nil && n >= 0 && n <= 100000 {
			if s[0] == '-' {
				n = -n
			}
			switch s[len(s)-1] {
			case 'd':
				return now.AddDate(0, 0, n), false, nil
			case 'w':
				return now.AddDate(0, 0, 7*n), false, nil
			case 'h':
				return now.Add(time.Duration(n) * time.Hour), false, nil
			case 'm':
				return now.Add(time.Duration(n) * time.Minute), false, nil
			}
		}
	}
	return t, false, jqlErr(v.pos, "err.jql.date", v.s)
}

func cmpOp(name, op string, pos int) error {
	switch op {
	case "=", "!=", ">", ">=", "<", "<=", "empty", "not empty":
		return nil
	}
	return jqlErr(pos, "err.jql.field_ops_cmp", name)
}

func jqlTime(col string) jqlFieldFn {
	return func(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
		if err := cmpOp(name, op, pos); err != nil {
			return "", nil, err
		}
		if op == "empty" || op == "not empty" {
			if col != "t.done_at" {
				return "", nil, jqlErr(pos, "err.jql.empty_resolved", name)
			}
			return emptyCond(op, col+" IS NULL"), nil, nil
		}
		at, dayOnly, err := c.when(vals[0])
		if err != nil {
			return "", nil, err
		}
		ts := func(t time.Time) string { return t.UTC().Format(store.TimeLayout) }
		if dayOnly && (op == "=" || op == "!=") {
			cond := "(" + col + " >= ? AND " + col + " < ?)"
			if op == "!=" {
				cond = jqlNot(cond)
			}
			return cond, []any{ts(at), ts(at.AddDate(0, 0, 1))}, nil
		}
		if dayOnly && (op == ">" || op == "<=") {
			at = at.AddDate(0, 0, 1) // «> 2026-12-01» — после этого дня целиком
			op = map[string]string{">": ">=", "<=": "<"}[op]
		}
		return col + " " + op + " ?", []any{ts(at)}, nil
	}
}

func jqlDue(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	return jqlDateCol(c, "t.due", name, op, vals, pos)
}

func jqlStart(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	return jqlDateCol(c, "t.start_date", name, op, vals, pos)
}

func jqlDateCol(c *jqlCompiler, col, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := cmpOp(name, op, pos); err != nil {
		return "", nil, err
	}
	if op == "empty" || op == "not empty" {
		return emptyCond(op, col+" IS NULL"), nil, nil
	}
	at, _, err := c.when(vals[0])
	if err != nil {
		return "", nil, err
	}
	cond := col + " " + op + " ?"
	if op == "!=" {
		cond = jqlNot(col + " = ?")
	}
	return cond, []any{at.Format(store.DateLayout)}, nil
}

func jqlKey(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil || op == "empty" || op == "not empty" {
		if err == nil {
			err = jqlErr(pos, "err.jql.key_empty")
		}
		return "", nil, err
	}
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		id, err := store.ResolveRef(ctx, c.q, v.s)
		if err != nil {
			if errors.Is(err, i18n.ErrNotFound) {
				c.note(func(f *store.JQLFacts) { f.Tasks = append(f.Tasks, -1) })
				return "t.id = ?", []any{-1}, nil // ключа нет — ничего не найдено, а не ошибка
			}
			return "", nil, jqlErr(v.pos, "err.jql.key", v.s)
		}
		c.note(func(f *store.JQLFacts) { f.Tasks = append(f.Tasks, id) })
		return "t.id = ?", []any{id}, nil
	})
}

func jqlParent(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil {
		return "", nil, err
	}
	const has = "SELECT 1 FROM task_links p WHERE p.kind = 'parent' AND p.dst = t.id"
	if op == "empty" || op == "not empty" {
		// невидимого родителя для читающего нет
		vis, args := store.VisSQL(ctx, "s.project")
		if vis != "" {
			vis = " AND p.src IN (SELECT s.id FROM tasks s WHERE " + vis + ")"
		}
		return emptyCond(op, "NOT EXISTS ("+has+vis+")"), args, nil
	}
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		id, err := store.ResolveRef(ctx, c.q, v.s)
		if err != nil || !store.TaskVisible(ctx, c.q, id) {
			return "", nil, jqlErr(v.pos, "err.jql.parent", v.s)
		}
		return "EXISTS (" + has + " AND p.src = ?)", []any{id}, nil
	})
}

func JqlPoints(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := cmpOp(name, op, pos); err != nil {
		return "", nil, err
	}
	if op == "empty" || op == "not empty" {
		return emptyCond(op, "t.points IS NULL"), nil, nil
	}
	n, err := strconv.ParseInt(vals[0].s, 10, 32) // столбец int4
	if err != nil {
		return "", nil, jqlErr(vals[0].pos, "err.jql.estimate", vals[0].s)
	}
	cond := "t.points " + op + " ?"
	if op == "!=" {
		cond = jqlNot("t.points = ?")
	}
	return cond, []any{n}, nil
}

func jqlBranch(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	has := store.GitBranchSQL
	switch op {
	case "empty", "not empty":
		return emptyCond(op, "NOT "+has+")"), nil, nil
	case "~", "!~":
		v := strings.ToLower(strings.TrimSpace(vals[0].s))
		if v == "" {
			return "", nil, jqlErr(vals[0].pos, "err.jql.empty_search")
		}
		c.note(func(f *store.JQLFacts) { f.Free = true })
		cond, args := store.TextMatch("ulower(gb.branch)", v)
		cond = has + " AND " + cond + ")"
		if op == "!~" {
			cond = jqlNot(cond)
		}
		return cond, args, nil
	}
	if err := eqOnly(name, op, pos); err != nil {
		return "", nil, err
	}
	c.note(func(f *store.JQLFacts) { f.Free = true })
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		return has + " AND gb.branch = ?)", []any{v.s}, nil
	})
}

func jqlPull(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	has := store.GitPullSQL
	if op == "empty" || op == "not empty" {
		return emptyCond(op, "NOT "+has+")"), nil, nil
	}
	if err := eqOnly(name, op, pos); err != nil {
		return "", nil, err
	}
	c.note(func(f *store.JQLFacts) { f.Free = true })
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		state := strings.ToLower(v.s)
		if state != "open" && state != "merged" && state != "closed" {
			return "", nil, jqlErr(v.pos, "err.jql.pr_value", v.s)
		}
		return has + " AND p.state = ?)", []any{state}, nil
	})
}

func jqlBlocked(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if op != "=" && op != "!=" {
		return "", nil, jqlErr(pos, "err.jql.blocked_eq")
	}
	yes := map[string]bool{"true": true, "yes": true, "да": true, "1": true}[strings.ToLower(vals[0].s)]
	no := map[string]bool{"false": true, "no": true, "нет": true, "0": true}[strings.ToLower(vals[0].s)]
	if !yes && !no {
		return "", nil, jqlErr(vals[0].pos, "err.jql.blocked_value", vals[0].s)
	}
	cond := store.OpenBlockerSQL
	if yes == (op == "!=") {
		cond = jqlNot(cond)
	}
	return cond, nil, nil
}
