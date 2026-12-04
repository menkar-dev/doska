package main

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"modernc.org/sqlite"
)

// Язык запросов — подмножество JQL.
//
//	project = taskboard AND type IN (bug, story) AND status != done ORDER BY priority, updated DESC
//	assignee = currentUser() AND sprint IN openSprints()
//	label = ui AND text ~ "вложения" AND created >= -7d
//
// Запрос компилируется в условие SQL поверх того же соединения, что и List
// (t — tasks, st — task_state, fv — версия, sp — спринт): все значения идут
// параметрами, имена полей и сортировок — только из белого списка ниже.
// Ошибка называет позицию и что ожидалось.

const jqlMaxLen = 2000

// Пределы формы запроса: SQLite откажет на глубине выражения ~1000 уже при
// выполнении, а сохранённый фильтр так и лежал бы сломанным. Поэтому
// глубина NOT и скобок и число условий проверяются при разборе — с позицией.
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
	s    string
	pos  int // позиция в символах, с 1
}

func (t jqlTok) is(kw string) bool { return t.kind == jWord && strings.EqualFold(t.s, kw) }

func (t jqlTok) show() string {
	switch t.kind {
	case jEOF:
		return "end of query"
	case jStr:
		return strconv.Quote(t.s)
	}
	return "«" + t.s + "»"
}

func jqlErr(pos int, format string, a ...any) error {
	return invalid("query, position %d: %s", pos, fmt.Sprintf(format, a...))
}

func lexJQL(src string) ([]jqlTok, error) {
	var out []jqlTok
	rs := []rune(src)
	for i := 0; i < len(rs); {
		r := rs[i]
		pos := i + 1
		switch {
		case unicode.IsSpace(r):
			i++
		case r == '(':
			out = append(out, jqlTok{jLP, "(", pos})
			i++
		case r == ')':
			out = append(out, jqlTok{jRP, ")", pos})
			i++
		case r == ',':
			out = append(out, jqlTok{jComma, ",", pos})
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
				return nil, jqlErr(pos, "string is not closed by a quote %c", r)
			}
			out = append(out, jqlTok{jStr, b.String(), pos})
			i = j + 1
		case strings.ContainsRune("=!~<>", r):
			op := string(r)
			if i+1 < len(rs) && (rs[i+1] == '=' || (r == '!' && rs[i+1] == '~')) {
				op += string(rs[i+1])
			}
			switch op {
			case "=", "!=", "~", "!~", ">", ">=", "<", "<=":
			default:
				return nil, jqlErr(pos, "operator %q: available are =, !=, ~, !~, >, >=, <, <=", op)
			}
			out = append(out, jqlTok{jOp, op, pos})
			i += utf8.RuneCountInString(op)
		default:
			j := i
			for j < len(rs) && !unicode.IsSpace(rs[j]) && !strings.ContainsRune(`()=!~<>,"'`, rs[j]) {
				j++
			}
			out = append(out, jqlTok{jWord, string(rs[i:j]), pos})
			i = j
		}
	}
	return append(out, jqlTok{jEOF, "", len(rs) + 1}), nil
}

// jqlVal — значение в условии: слово, строка в кавычках или функция.
type jqlVal struct {
	s      string
	quoted bool
	fn     bool
	pos    int
}

type jqlParser struct {
	toks    []jqlTok
	i       int
	c       *jqlCompiler
	depth   int // вложенность NOT и скобок
	clauses int
}

// enter — на шаг глубже (NOT или скобка); выход — p.depth--.
func (p *jqlParser) enter(t jqlTok) error {
	p.depth++
	if p.depth > jqlMaxDepth {
		return jqlErr(t.pos, "nesting too deep: more than %d NOT and parentheses in a row — simplify the query", jqlMaxDepth)
	}
	return nil
}

func (p *jqlParser) peek() jqlTok { return p.toks[p.i] }
func (p *jqlParser) next() jqlTok { t := p.toks[p.i]; p.i++; return t }

// jqlQuery — скомпилированный запрос.
type jqlQuery struct {
	Where    string
	Args     []any
	Order    string
	Projects bool // в запросе есть project — архивные проекты не прячем
}

// compileJQL — запрос в условие и порядок SQL.
func compileJQL(q querier, d dialect, src string, now time.Time) (*jqlQuery, error) {
	src = strings.TrimSpace(src)
	if len(src) > jqlMaxLen {
		return nil, invalid("query is longer than %d bytes", jqlMaxLen)
	}
	toks, err := lexJQL(src)
	if err != nil {
		return nil, err
	}
	c := &jqlCompiler{q: q, d: d, now: now}
	p := &jqlParser{toks: toks, c: c}
	out := &jqlQuery{}
	if !p.peek().is("order") && p.peek().kind != jEOF {
		cond, args, err := p.orExpr()
		if err != nil {
			return nil, err
		}
		out.Where, out.Args = cond, args
	}
	if p.peek().is("order") {
		p.next()
		if t := p.next(); !t.is("by") {
			return nil, jqlErr(t.pos, "expected BY after ORDER, not %s", t.show())
		}
		var items []string
		for {
			t := p.next()
			if t.kind != jWord && t.kind != jStr {
				return nil, jqlErr(t.pos, "expected a sort field (%s), not %s", jqlOrderNames, t.show())
			}
			col, ok := jqlOrder[strings.ToLower(t.s)]
			if !ok {
				return nil, jqlErr(t.pos, "no sorting by %q: %s", t.s, jqlOrderNames)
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
					items = append(items, d.byteOrder(part.expr)+dir)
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
		return nil, jqlErr(t.pos, "unexpected %s: conditions are joined by AND/OR, sorting is ORDER BY at the end", t.show())
	}
	out.Projects = c.projects
	return out, nil
}

func (p *jqlParser) orExpr() (string, []any, error) {
	cond, args, err := p.andExpr()
	if err != nil {
		return "", nil, err
	}
	for p.peek().is("or") {
		p.next()
		c2, a2, err := p.andExpr()
		if err != nil {
			return "", nil, err
		}
		cond, args = "("+cond+" OR "+c2+")", append(args, a2...)
	}
	return cond, args, nil
}

func (p *jqlParser) andExpr() (string, []any, error) {
	cond, args, err := p.notExpr()
	if err != nil {
		return "", nil, err
	}
	for p.peek().is("and") {
		p.next()
		c2, a2, err := p.notExpr()
		if err != nil {
			return "", nil, err
		}
		cond, args = "("+cond+" AND "+c2+")", append(args, a2...)
	}
	return cond, args, nil
}

func (p *jqlParser) notExpr() (string, []any, error) {
	if p.peek().is("not") {
		if err := p.enter(p.next()); err != nil {
			return "", nil, err
		}
		p.c.neg++
		defer func() { p.depth--; p.c.neg-- }()
		cond, args, err := p.notExpr()
		return jqlNot(cond), args, err
	}
	if p.peek().kind == jLP {
		open := p.next()
		if err := p.enter(open); err != nil {
			return "", nil, err
		}
		defer func() { p.depth-- }()
		cond, args, err := p.orExpr()
		if err != nil {
			return "", nil, err
		}
		if t := p.next(); t.kind != jRP {
			return "", nil, jqlErr(t.pos, "parenthesis opened at position %d is not closed: expected \")\", not %s", open.pos, t.show())
		}
		return cond, args, nil
	}
	return p.clause()
}

// jqlNot — отрицание, при котором NULL считается «нет» (иначе NOT NULL
// выкинуло бы задачу из обеих половин).
func jqlNot(cond string) string { return "NOT COALESCE((" + cond + "), false)" }

func (p *jqlParser) clause() (string, []any, error) {
	ft := p.next()
	if p.clauses++; p.clauses > jqlMaxClauses {
		return "", nil, jqlErr(ft.pos, "more than %d conditions in one query — split it or use IN (…)", jqlMaxClauses)
	}
	if ft.kind != jWord && ft.kind != jStr {
		return "", nil, jqlErr(ft.pos, "expected a field (%s), not %s", jqlFieldNames, ft.show())
	}
	// is: blocked / is:blocked — у задачи есть открытые блокеры.
	if low := strings.ToLower(ft.s); low == "is:" || strings.HasPrefix(low, "is:") {
		val := ft.s[3:]
		pos := ft.pos
		if val == "" {
			n := p.next()
			if n.kind != jWord && n.kind != jStr {
				return "", nil, jqlErr(n.pos, "expected a flag after is: (%s), not %s", jqlFlagNames, n.show())
			}
			val, pos = n.s, n.pos
		}
		if !strings.EqualFold(val, "blocked") {
			return "", nil, jqlErr(pos, "no flag %q: %s", val, jqlFlagNames)
		}
		return openBlockerSQL, nil, nil
	}
	field, ok := jqlFields[strings.ToLower(ft.s)]
	if !ok {
		return "", nil, jqlErr(ft.pos, "no field %q: %s", ft.s, jqlFieldNames)
	}
	// Оператор.
	var op string
	t := p.next()
	switch {
	case t.kind == jOp:
		op = t.s
	case t.is("in"):
		op = "in"
	case t.is("not"):
		if n := p.next(); n.is("in") {
			op = "not in"
		} else {
			return "", nil, jqlErr(n.pos, "expected IN after NOT, not %s", n.show())
		}
	case t.is("is"):
		neg := false
		if p.peek().is("not") {
			p.next()
			neg = true
		}
		if n := p.next(); !n.is("empty") && !n.is("null") {
			return "", nil, jqlErr(n.pos, "expected EMPTY after IS, not %s", n.show())
		}
		op = "empty"
		if neg {
			op = "not empty"
		}
	default:
		return "", nil, jqlErr(t.pos, "expected an operator after field %s (=, !=, ~, >, <, IN, NOT IN, IS EMPTY), not %s", ft.s, t.show())
	}
	var vals []jqlVal
	switch op {
	case "empty", "not empty":
	case "in", "not in":
		// IN openSprints() — функция вместо списка.
		if n := p.peek(); n.kind == jWord && p.toks[p.i+1].kind == jLP && p.toks[p.i+2].kind == jRP {
			v, err := p.value()
			if err != nil {
				return "", nil, err
			}
			vals = append(vals, v)
			break
		}
		if n := p.next(); n.kind != jLP {
			return "", nil, jqlErr(n.pos, "expected a parenthesized list after IN: (a, b), not %s", n.show())
		}
		for {
			v, err := p.value()
			if err != nil {
				return "", nil, err
			}
			vals = append(vals, v)
			if len(vals) > 100 {
				return "", nil, jqlErr(v.pos, "more than 100 values in the IN list")
			}
			n := p.next()
			if n.kind == jRP {
				break
			}
			if n.kind != jComma {
				return "", nil, jqlErr(n.pos, "expected \",\" or \")\" in the IN list, not %s", n.show())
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
				return "", nil, jqlErr(v.pos, "EMPTY is compared only with = / != or IS [NOT] EMPTY")
			}
		} else {
			vals = []jqlVal{v}
		}
	}
	return field(p.c, ft.s, op, vals, ft.pos)
}

func (p *jqlParser) value() (jqlVal, error) {
	t := p.next()
	switch t.kind {
	case jStr:
		return jqlVal{s: t.s, quoted: true, pos: t.pos}, nil
	case jWord:
		if p.peek().kind == jLP {
			p.next()
			if n := p.next(); n.kind != jRP {
				return jqlVal{}, jqlErr(n.pos, "function %s() takes no arguments: expected \")\", not %s", t.s, n.show())
			}
			return jqlVal{s: strings.ToLower(t.s), fn: true, pos: t.pos}, nil
		}
		if strings.EqualFold(t.s, "and") || strings.EqualFold(t.s, "or") || strings.EqualFold(t.s, "order") {
			return jqlVal{}, jqlErr(t.pos, "expected a value, not %s (a quoted word is a value)", t.show())
		}
		return jqlVal{s: t.s, pos: t.pos}, nil
	}
	return jqlVal{}, jqlErr(t.pos, "expected a value, not %s", t.show())
}

// ---------- поля ----------

type jqlCompiler struct {
	q        querier
	d        dialect
	now      time.Time
	projects bool
	neg      int // сколько NOT над текущим условием
}

type jqlFieldFn func(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error)

var jqlFields map[string]jqlFieldFn

// jqlFlagNames — признаки после is:.
const jqlFlagNames = "is: blocked"

const jqlFieldNames = "project, status, category, type, label, assignee, priority, sprint, fixVersion, text, title, " +
	"description, created, updated, resolved, due, key, parent, estimate, blocked"

// jqlOrderTerm — одно выражение ORDER BY поля. nullFlag — признак «пусто» (X IS NULL): идёт первым без
// направления, чтобы пустые были в конце при любом направлении; text — текст, сравниваемый побайтово на
// обоих бэкендах (dialect.byteOrder). Выражение хранится целиком, а не строкой с разделителем: в нём
// могут быть и запятая, и пробел (COALESCE(t.project, '')).
type jqlOrderTerm struct {
	expr           string
	text, nullFlag bool
}

func ordNum(e string) []jqlOrderTerm  { return []jqlOrderTerm{{expr: e}} }
func ordText(e string) []jqlOrderTerm { return []jqlOrderTerm{{expr: e, text: true}} }
func ordNullsLast(e string) []jqlOrderTerm {
	return []jqlOrderTerm{{expr: e + " IS NULL", nullFlag: true}, {expr: e}}
}

var jqlOrder = map[string][]jqlOrderTerm{
	"rank": ordNum("t.rank"), "priority": ordNum("t.priority"), "created": ordNum("t.id"), "updated": ordNum("t.updated_at"),
	"key": ordNum("t.id"), "id": ordNum("t.id"), "due": ordNullsLast("t.due"), "start": ordNullsLast("t.start_date"),
	"startdate": ordNullsLast("t.start_date"), "status": ordNum("st.pos"), "category": ordText("st.category"),
	"estimate": ordNullsLast("t.points"), "points": ordNullsLast("t.points"), "type": ordText("t.type"),
	"assignee": ordText("t.assignee"), "project": ordText("COALESCE(t.project, '')"), "title": ordText("t.title"),
	"summary": ordText("t.title"), "resolved": ordNullsLast("t.done_at"),
}

const jqlOrderNames = "rank, priority, created, updated, key, due, status, category, estimate, type, assignee, project, title, resolved"

func init() {
	// ulower — lower() с Юникодом: встроенный в SQLite понижает только ASCII,
	// и «Вложения» не находилось бы по «вложения». Только в запросах — в
	// схеме (индексах, CHECK) его нет, иначе базу не открыл бы sqlite3.
	sqlite.MustRegisterDeterministicScalarFunction("ulower", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		switch v := args[0].(type) {
		case string:
			return strings.ToLower(v), nil
		case []byte:
			return strings.ToLower(string(v)), nil
		}
		return args[0], nil
	})
	jqlFields = map[string]jqlFieldFn{
		"project": jqlProject, "status": jqlStatus, "category": jqlCategory, "statuscategory": jqlCategory,
		"type": jqlType, "issuetype": jqlType, "label": jqlLabel, "labels": jqlLabel, "tag": jqlLabel,
		"assignee": jqlAssignee, "priority": jqlPriority, "sprint": jqlSprint,
		"fixversion": jqlFixVersion, "version": jqlFixVersion, "release": jqlFixVersion,
		"text": jqlText("t.search"), "title": jqlText("ulower(t.title)"), "summary": jqlText("ulower(t.title)"),
		"description": jqlText("ulower(t.description)"),
		"created":     jqlTime("t.created_at"), "updated": jqlTime("t.updated_at"), "resolved": jqlTime("t.done_at"),
		"due": jqlDue, "start": jqlStart, "startdate": jqlStart, "key": jqlKey, "id": jqlKey, "issue": jqlKey, "issuekey": jqlKey, "parent": jqlParent,
		"estimate": jqlPoints, "points": jqlPoints, "storypoints": jqlPoints, "blocked": jqlBlocked,
	}
}

// eqOnly — для полей-перечислений: =, !=, IN, NOT IN и EMPTY.
func eqOnly(name, op string, pos int) error {
	switch op {
	case "=", "!=", "in", "not in", "empty", "not empty":
		return nil
	}
	return jqlErr(pos, "field %s is compared with =, !=, IN, NOT IN or IS [NOT] EMPTY, not %s", name, op)
}

// anyOf собирает «одно из» по условию на значение; != и NOT IN — отрицание.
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

// emptyCond — IS [NOT] EMPTY по условию пустоты.
func emptyCond(op, isEmpty string) string {
	if op == "empty" {
		return "(" + isEmpty + ")"
	}
	return jqlNot(isEmpty)
}

func listOf(q querier, query string, args ...any) string {
	vs, _ := stringList(q, query, args...)
	return optStr(strings.Join(vs, ", "))
}

func jqlProject(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil {
		return "", nil, err
	}
	// Архивные проекты открывает только положительное упоминание: project !=
	// x, NOT IN или NOT (project = x) — не повод показывать весь архив.
	c.projects = c.projects || (c.neg%2 == 0 && (op == "=" || op == "in"))
	if op == "empty" || op == "not empty" {
		return emptyCond(op, "COALESCE(t.project, '') = ''"), nil, nil
	}
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		var key string
		err := c.q.QueryRow(`SELECT key FROM projects WHERE key = ulower(?1) OR prefix = upper(?1) OR ulower(name) = ulower(?1)`, v.s).Scan(&key)
		if err != nil {
			return "", nil, jqlErr(v.pos, "project %q does not exist; existing: %s", v.s, listOf(c.q, `SELECT key FROM projects ORDER BY `+c.d.byteOrder("key")))
		}
		return "t.project = ?", []any{key}, nil
	})
}

func jqlStatus(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil {
		return "", nil, err
	}
	if op == "empty" || op == "not empty" {
		return "", nil, jqlErr(pos, "every issue has a status — EMPTY is impossible")
	}
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		keys, _ := stringList(c.q, `SELECT DISTINCT key FROM workflow_statuses WHERE key = ? OR ulower(label) = ulower(?)`, v.s, v.s)
		// Статуса blocked больше нет (DOSKA-60): старые запросы и сохранённые
		// фильтры читаются как «есть открытые блокеры», а не падают — и в кавычках
		// тоже. Статус с таким именем, заведённый владельцем позже, имеет приоритет.
		if len(keys) == 0 && !v.fn && strings.EqualFold(v.s, "blocked") {
			return openBlockerSQL, nil, nil
		}
		if len(keys) == 0 {
			return "", nil, jqlErr(v.pos, "status %q is not in any workflow; existing: %s", v.s,
				listOf(c.q, `SELECT key FROM workflow_statuses GROUP BY key ORDER BY `+c.d.byteOrder("key")))
		}
		ph := strings.TrimSuffix(strings.Repeat("?,", len(keys)), ",")
		args := make([]any, len(keys))
		for i, k := range keys {
			args[i] = k
		}
		return "t.status IN (" + ph + ")", args, nil
	})
}

func jqlCategory(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil || op == "empty" || op == "not empty" {
		if err == nil {
			err = jqlErr(pos, "every issue has a category — EMPTY is impossible")
		}
		return "", nil, err
	}
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		k := strings.ToLower(v.s)
		for _, cat := range []string{"backlog", "active", "waiting", "done", "cancelled"} {
			for _, l := range langs { // подпись категории на любом языке каталога: «In progress», «В работе»
				if strings.EqualFold(tr(l, "cat."+cat), v.s) {
					k = cat
				}
			}
		}
		if !validCategory(k) {
			return "", nil, jqlErr(v.pos, "category %q: backlog, active, waiting, done, cancelled", v.s)
		}
		return "st.category = ?", []any{k}, nil
	})
}

func jqlType(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil || op == "empty" || op == "not empty" {
		if err == nil {
			err = jqlErr(pos, "every issue has a type — EMPTY is impossible")
		}
		return "", nil, err
	}
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		t, err := normType(v.s)
		if err != nil {
			return "", nil, jqlErr(v.pos, "type %q: task, bug, story, epic, subtask", v.s)
		}
		return "t.type = ?", []any{t}, nil
	})
}

func jqlLabel(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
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

func jqlAssignee(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil {
		return "", nil, err
	}
	if op == "empty" || op == "not empty" {
		return emptyCond(op, "t.assignee = ''"), nil, nil
	}
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		a := v.s
		if v.fn {
			if v.s != "currentuser" {
				return "", nil, jqlErr(v.pos, "assignee has no function %s(): currentUser() is the owner", v.s)
			}
			a = owner
		}
		return "t.assignee = ?", []any{normAssignee(a)}, nil
	})
}

func jqlPriority(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	switch op {
	case "empty", "not empty", "~", "!~":
		return "", nil, jqlErr(pos, "priority is compared with =, !=, IN, >, <: P0 is the highest")
	}
	parse := func(v jqlVal) (int, error) {
		n, err := ParsePriority(v.s)
		if err != nil {
			return 0, jqlErr(v.pos, "priority %q: P0–P3", v.s)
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

func jqlSprint(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil {
		return "", nil, err
	}
	if op == "empty" || op == "not empty" {
		return emptyCond(op, "t.sprint IS NULL"), nil, nil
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
			return "", nil, jqlErr(v.pos, "sprint has no function %s(): openSprints(), futureSprints(), closedSprints()", v.s)
		}
		if n, err := strconv.ParseInt(strings.TrimPrefix(v.s, "#"), 10, 64); err == nil && !v.quoted {
			return "(t.sprint = ? OR t.id IN (SELECT task_id FROM sprint_tasks WHERE sprint_id = ?))", []any{n, n}, nil
		}
		return `(sp.name = ? OR t.id IN (SELECT m.task_id FROM sprint_tasks m JOIN sprints x ON x.id = m.sprint_id
			WHERE x.name = ?))`, []any{v.s, v.s}, nil
	})
}

func jqlFixVersion(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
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
			return "", nil, jqlErr(v.pos, "version has no function %s(): releasedVersions(), unreleasedVersions()", v.s)
		}
		if n, err := strconv.ParseInt(strings.TrimPrefix(v.s, "#"), 10, 64); err == nil && !v.quoted {
			return "t.fix_version = ?", []any{n}, nil
		}
		return "fv.name = ?", []any{v.s}, nil
	})
}

func jqlText(col string) jqlFieldFn {
	return func(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
		if op != "~" && op != "!~" {
			return "", nil, jqlErr(pos, "field %s is searched with ~ (contains) or !~", name)
		}
		v := strings.ToLower(strings.TrimSpace(vals[0].s))
		if v == "" {
			return "", nil, jqlErr(vals[0].pos, "empty search string")
		}
		cond, args := textMatch(col, v)
		if op == "!~" {
			cond = jqlNot(cond)
		}
		return cond, args, nil
	}
}

// jqlWhen — момент из значения: YYYY-MM-DD[ HH:MM], относительный -7d/-2w/-3h/-30m
// или функция now(), startOfDay(), startOfWeek(), startOfMonth(). dayOnly —
// дата без времени (для «= день»).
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
		return t, false, jqlErr(v.pos, "date has no function %s(): now(), startOfDay(), startOfWeek(), startOfMonth()", v.s)
	}
	s := strings.TrimSpace(v.s)
	if d, err := time.ParseInLocation(dateLayout, s, now.Location()); err == nil {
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
	return t, false, jqlErr(v.pos, "date %q: YYYY-MM-DD, \"YYYY-MM-DD HH:MM\", -7d, -2w, -3h or now(), startOfDay(), startOfWeek()", v.s)
}

func cmpOp(name, op string, pos int) error {
	switch op {
	case "=", "!=", ">", ">=", "<", "<=", "empty", "not empty":
		return nil
	}
	return jqlErr(pos, "field %s is compared with =, !=, >, >=, <, <= or IS [NOT] EMPTY", name)
}

func jqlTime(col string) jqlFieldFn {
	return func(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
		if err := cmpOp(name, op, pos); err != nil {
			return "", nil, err
		}
		if op == "empty" || op == "not empty" {
			if col != "t.done_at" {
				return "", nil, jqlErr(pos, "every issue has %s — EMPTY is possible only for resolved", name)
			}
			return emptyCond(op, col+" IS NULL"), nil, nil
		}
		at, dayOnly, err := c.when(vals[0])
		if err != nil {
			return "", nil, err
		}
		ts := func(t time.Time) string { return t.UTC().Format(timeLayout) }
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

func jqlDue(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	return jqlDateCol(c, "t.due", name, op, vals, pos)
}

func jqlStart(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	return jqlDateCol(c, "t.start_date", name, op, vals, pos)
}

// jqlDateCol — сравнение столбца-даты (YYYY-MM-DD) с датой или функцией.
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
	return cond, []any{at.Format(dateLayout)}, nil
}

func jqlKey(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil || op == "empty" || op == "not empty" {
		if err == nil {
			err = jqlErr(pos, "every issue has a key — EMPTY is impossible")
		}
		return "", nil, err
	}
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		id, err := resolveRef(c.q, v.s)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return "t.id = ?", []any{-1}, nil // ключа нет — ничего не найдено, а не ошибка
			}
			return "", nil, jqlErr(v.pos, "key %q: a number (12) or a key (TSK-12)", v.s)
		}
		return "t.id = ?", []any{id}, nil
	})
}

func jqlParent(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := eqOnly(name, op, pos); err != nil {
		return "", nil, err
	}
	const has = "SELECT 1 FROM task_links p WHERE p.kind = 'parent' AND p.dst = t.id"
	if op == "empty" || op == "not empty" {
		return emptyCond(op, "NOT EXISTS ("+has+")"), nil, nil
	}
	return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
		id, err := resolveRef(c.q, v.s)
		if err != nil {
			return "", nil, jqlErr(v.pos, "parent %q: a number (12) or key (TSK-12) of an existing issue", v.s)
		}
		return "EXISTS (" + has + " AND p.src = ?)", []any{id}, nil
	})
}

func jqlPoints(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if err := cmpOp(name, op, pos); err != nil {
		return "", nil, err
	}
	if op == "empty" || op == "not empty" {
		return emptyCond(op, "t.points IS NULL"), nil, nil
	}
	n, err := strconv.Atoi(vals[0].s)
	if err != nil {
		return "", nil, jqlErr(vals[0].pos, "estimate %q: a number of SP", vals[0].s)
	}
	cond := "t.points " + op + " ?"
	if op == "!=" {
		cond = jqlNot("t.points = ?")
	}
	return cond, []any{n}, nil
}

func jqlBlocked(c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
	if op != "=" && op != "!=" {
		return "", nil, jqlErr(pos, "blocked = true or blocked = false")
	}
	yes := map[string]bool{"true": true, "yes": true, "да": true, "1": true}[strings.ToLower(vals[0].s)]
	no := map[string]bool{"false": true, "no": true, "нет": true, "0": true}[strings.ToLower(vals[0].s)]
	if !yes && !no {
		return "", nil, jqlErr(vals[0].pos, "blocked: true or false, not %q", vals[0].s)
	}
	cond := openBlockerSQL
	if yes == (op == "!=") {
		cond = jqlNot(cond)
	}
	return cond, nil, nil
}
