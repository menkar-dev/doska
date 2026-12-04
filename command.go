package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// Команда над задачами (DOSKA-70, docs/youtrack-ux-spec.md §4.4): «sprint next state in progress
// tag ui» — пары «слово значение». Сервер разбирает строку по справочникам (статусы, спринты, релизы,
// исполнители), собирает BulkInput и отдаёт его пакетной правке: её правила, транзакция «всё или
// ничего» и пробный прогон — те же, второй путь записи не заведён. Клиент ничего не угадывает.
//
// Позиции в ошибках — в символах (рунах), с нуля, как from/to у подсказки; в error.pos подсказки —
// с единицы, как у JQL.

// cmdMax — потолок длины команды в байтах.
const cmdMax = 2000

// cmdValueWords — сколько слов подряд берёт значение с пробелами («in progress», имя спринта).
const cmdValueWords = 6

// CommandError — ошибка разбора: где и что ждали.
type CommandError struct {
	Offset   int      `json:"offset"` // с нуля, в символах
	Length   int      `json:"length"` // сколько символов виновато (0 — конец строки)
	Message  string   `json:"message"`
	Expected []string `json:"expected,omitempty"`
}

func (e *CommandError) Error() string {
	s := fmt.Sprintf("command, position %d: %s", e.Offset+1, e.Message)
	if len(e.Expected) > 0 {
		s += " (expected: " + strings.Join(e.Expected, ", ") + ")"
	}
	return s
}

func (e *CommandError) Unwrap() error { return ErrInvalid }

// cmdTok — слово команды или значение в кавычках; [start, end) — символы.
type cmdTok struct {
	s      string
	start  int
	end    int
	quoted bool
	open   bool // кавычка не закрыта
}

func scanCommand(rs []rune) []cmdTok {
	var out []cmdTok
	for i := 0; i < len(rs); {
		r := rs[i]
		switch {
		case unicode.IsSpace(r):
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
			t := cmdTok{s: b.String(), start: i, end: j + 1, quoted: true}
			if j >= len(rs) {
				t.end, t.open = len(rs), true
			}
			out = append(out, t)
			i = t.end
		default:
			j := i
			for j < len(rs) && !unicode.IsSpace(rs[j]) {
				j++
			}
			out = append(out, cmdTok{s: string(rs[i:j]), start: i, end: j})
			i = j
		}
	}
	return out
}

// cmdVal — одно допустимое значение слова: что показать, как пишется, во что превращается.
type cmdVal struct {
	text     string   // что показать и вставить
	accept   []string // допустимые написания (без учёта регистра), включая text
	value    string   // что уходит в пакетную правку
	category string
	hint     string
	color    string
	count    *int
}

// cmdWord — слово грамматики §4.4.
type cmdWord struct {
	name    string
	field   string // поле пакетной правки
	hint    string
	free    bool // значение вне справочника принимается одним словом (метка, исполнитель)
	numeric bool // число принимается как есть (номер спринта, релиза)
}

var cmdWords = []cmdWord{
	{name: "state", field: "status", hint: "Move to a status"},
	{name: "for", field: "assignee", hint: "Assign to me or a name", free: true},
	{name: "assignee", field: "assignee", hint: "Assign to me, a name or none", free: true},
	{name: "priority", field: "priority", hint: "P0–P3 or Critical, High, Normal, Low"},
	{name: "sprint", field: "sprint", hint: "current, next, backlog or a name", numeric: true},
	{name: "version", field: "fix_version", hint: "Release name or none", numeric: true},
	{name: "tag", field: "add_labels", hint: "Add a label", free: true},
	{name: "untag", field: "remove_labels", hint: "Remove a label", free: true},
	{name: "type", field: "type", hint: "Task, Bug, Story, Epic, Subtask"},
	{name: "estimate", field: "estimate", hint: "Story points: 1, 2, 3, 5, 8, 13"},
	{name: "parent", field: "parent", hint: "Parent task key", free: true},
}

func cmdWordOf(s string) *cmdWord {
	for i := range cmdWords {
		if strings.EqualFold(cmdWords[i].name, s) {
			return &cmdWords[i]
		}
	}
	return nil
}

func cmdWordNames() []string {
	out := make([]string, len(cmdWords))
	for i, w := range cmdWords {
		out[i] = w.name
	}
	return out
}

func (w *cmdWord) isNumber(s string) bool {
	if !w.numeric || s == "" {
		return false
	}
	_, err := strconv.ParseUint(s, 10, 32)
	return err == nil
}

// cmdRefs — справочники, по которым разбираются значения.
type cmdRefs struct {
	statuses  []cmdVal
	sprints   []cmdVal
	versions  []cmdVal
	assignees []cmdVal
	labels    []cmdVal
	epics     []cmdVal
}

func (s *Store) loadCmdRefs(ctx context.Context) (*cmdRefs, error) {
	r := &cmdRefs{}
	counts, err := s.countBy(ctx, `SELECT status, COUNT(*) FROM tasks GROUP BY status`)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT ws.key, ws.label, ws.category, ws.color, w.name
		FROM workflow_statuses ws JOIN workflows w ON w.id = ws.workflow_id ORDER BY w.id, ws.pos`)
	if err != nil {
		return nil, err
	}
	seen := map[string]int{}
	for rows.Next() {
		var key, label, cat, color, wf string
		if err := rows.Scan(&key, &label, &cat, &color, &wf); err != nil {
			rows.Close()
			return nil, err
		}
		if i, ok := seen[key]; ok {
			if !strings.Contains(r.statuses[i].hint, wf) {
				r.statuses[i].hint += ", " + wf
			}
			continue
		}
		seen[key] = len(r.statuses)
		r.statuses = append(r.statuses, cmdVal{text: label, accept: []string{label, key, strings.ReplaceAll(key, "_", " ")}, value: key, category: cat, color: color, hint: wf, count: ptrCount(counts[key])})
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if err := s.cmdQuery(ctx, `SELECT s.name, s.state FROM sprints s
		ORDER BY CASE s.state WHEN 'active' THEN 0 WHEN 'planned' THEN 1 ELSE 2 END, s.id DESC`, func(a, b string) {
		r.sprints = append(r.sprints, cmdVal{text: a, accept: []string{a}, value: a, category: "sprint", hint: b})
	}); err != nil {
		return nil, err
	}
	if err := s.cmdQuery(ctx, `SELECT name, MIN(status) FROM versions GROUP BY name ORDER BY MIN(status) DESC, MAX(id) DESC`, func(a, b string) {
		r.versions = append(r.versions, cmdVal{text: a, accept: []string{a}, value: a, category: "release", hint: b})
	}); err != nil {
		return nil, err
	}
	if err := s.cmdQuery(ctx, `SELECT assignee, COUNT(*) FROM tasks WHERE assignee <> '' GROUP BY assignee ORDER BY COUNT(*) DESC, assignee`, func(a, n string) {
		c, _ := strconv.Atoi(n)
		v := cmdVal{text: a, accept: []string{a}, value: a, category: "assignee", count: ptrCount(c), hint: "agent"}
		if a == owner {
			v.hint = "owner"
		}
		r.assignees = append(r.assignees, v)
	}); err != nil {
		return nil, err
	}
	if err := s.cmdQuery(ctx, `SELECT l.key, l.color || '|' || COUNT(g.task_id) FROM labels l LEFT JOIN task_tags g ON g.tag = l.key
		GROUP BY l.key ORDER BY COUNT(g.task_id) DESC, l.key`, func(a, b string) {
		color, n, _ := strings.Cut(b, "|")
		c, _ := strconv.Atoi(n)
		r.labels = append(r.labels, cmdVal{text: a, accept: []string{a}, value: a, category: "label", color: color, count: ptrCount(c)})
	}); err != nil {
		return nil, err
	}
	if err := s.cmdQuery(ctx, `SELECT COALESCE(p.prefix || '-' || t.seq, '#' || t.id), t.title FROM tasks t
		LEFT JOIN projects p ON p.key = t.project WHERE t.type = 'epic' ORDER BY t.updated_at DESC LIMIT 40`, func(a, b string) {
		r.epics = append(r.epics, cmdVal{text: a, accept: []string{a}, value: a, category: "issue", hint: b})
	}); err != nil {
		return nil, err
	}
	return r, nil
}

// cmdQuery читает пары столбцов (второй приводится к строке).
func (s *Store) cmdQuery(ctx context.Context, q string, each func(a, b string)) error {
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a string
		var b any
		if err := rows.Scan(&a, &b); err != nil {
			return err
		}
		each(a, fmt.Sprint(b))
	}
	return rows.Err()
}

func staticVal(text, value, hint string, accept ...string) cmdVal {
	return cmdVal{text: text, value: value, hint: hint, accept: append([]string{text}, accept...)}
}

// values — допустимые значения слова.
func (r *cmdRefs) values(w *cmdWord) []cmdVal {
	switch w.name {
	case "state":
		return r.statuses
	case "for", "assignee":
		out := []cmdVal{staticVal("me", "me", "You")}
		out = append(out, staticVal("none", "", "Unassign"))
		return append(out, r.assignees...)
	case "priority":
		return []cmdVal{
			staticVal("P0", "P0", "Critical", "critical", "0"), staticVal("P1", "P1", "High", "high", "1"),
			staticVal("P2", "P2", "Normal", "normal", "2"), staticVal("P3", "P3", "Low", "low", "3"),
		}
	case "sprint":
		return append([]cmdVal{
			staticVal("current", "active", "The running sprint"), staticVal("next", "next", "The nearest planned sprint"),
			staticVal("backlog", "backlog", "Take out of the sprint"),
		}, r.sprints...)
	case "version":
		return append([]cmdVal{staticVal("none", "none", "Clear the release")}, r.versions...)
	case "tag", "untag":
		return r.labels
	case "type":
		var out []cmdVal
		for _, t := range taskTypes {
			out = append(out, staticVal(t.Key, t.Key, t.Label, t.Label, tr(langRU, "type."+t.Key)))
		}
		return out
	case "estimate":
		out := []cmdVal{staticVal("none", "0", "Clear the estimate")}
		for _, p := range pointScale {
			n := strconv.Itoa(p)
			out = append(out, staticVal(n, n, "SP", n+"sp", n+" sp"))
		}
		return out
	case "parent":
		// Эпики — только подсказка (LIMIT 40); любой ключ задачи проверяется напрямую в разборе.
		return append([]cmdVal{staticVal("none", "none", "Clear the parent")}, r.epics...)
	}
	return nil
}

// matchValue — самое длинное совпадение слов toks[i:] со значениями справочника.
// Заключённое в кавычки слово — значение целиком и с соседями не склеивается.
func matchValue(toks []cmdTok, i int, vals []cmdVal) (int, *cmdVal) {
	for k := min(len(toks)-i, cmdValueWords); k >= 1; k-- {
		parts := make([]string, k)
		bad := false
		for j := 0; j < k; j++ {
			t := toks[i+j]
			if t.quoted && k > 1 {
				bad = true
				break
			}
			parts[j] = t.s
		}
		if bad {
			continue
		}
		joined := strings.Join(parts, " ")
		for vi := range vals {
			for _, a := range vals[vi].accept {
				if strings.EqualFold(a, joined) {
					return k, &vals[vi]
				}
			}
		}
	}
	return 0, nil
}

// CommandStep — одно «слово значение» разобранной команды.
type CommandStep struct {
	Word   string `json:"word"`
	Value  string `json:"value"`
	Field  string `json:"field"` // поле пакетной правки: status, assignee, add_labels…
	Offset int    `json:"offset"`
	Length int    `json:"length"`
}

// ParsedCommand — разбор: шаги и собранная пакетная правка (без задач, автора и комментария).
type ParsedCommand struct {
	Steps []CommandStep
	In    BulkInput
}

func expectedOf(vals []cmdVal) []string {
	var out []string
	for _, v := range vals {
		out = append(out, v.text)
		if len(out) == 12 {
			break
		}
	}
	return out
}

// ParseCommand разбирает команду по справочникам. author — кому «me»: пусто — владельцу.
func (s *Store) ParseCommand(ctx context.Context, text, author string) (*ParsedCommand, error) {
	refs, err := s.loadCmdRefs(ctx)
	if err != nil {
		return nil, err
	}
	return s.parseCommandWith(ctx, refs, text, author)
}

func (s *Store) parseCommandWith(ctx context.Context, refs *cmdRefs, text, author string) (*ParsedCommand, error) {
	if len(text) > cmdMax {
		return nil, invalid("command is longer than %d bytes", cmdMax)
	}
	rs := []rune(text)
	toks := scanCommand(rs)
	if len(toks) == 0 {
		return nil, &CommandError{Offset: 0, Message: "empty command: a \"word value\" pair is required", Expected: cmdWordNames()}
	}
	me := normAssignee(author)
	if strings.TrimSpace(author) == "" {
		me = owner
	}
	pc := &ParsedCommand{}
	used := map[string]bool{}
	for i := 0; i < len(toks); {
		wt := toks[i]
		w := cmdWordOf(wt.s)
		if w == nil || wt.quoted {
			return nil, &CommandError{Offset: wt.start, Length: wt.end - wt.start, Message: fmt.Sprintf("unknown word \"%s\"", wt.s), Expected: cmdWordNames()}
		}
		if i+1 >= len(toks) {
			return nil, &CommandError{Offset: len(rs), Message: fmt.Sprintf("a value is required after \"%s\"", w.name), Expected: expectedOf(refs.values(w))}
		}
		// Одно поле — одно слово; метки копятся, for и assignee — оба про исполнителя.
		if w.field != "add_labels" && w.field != "remove_labels" && used[w.field] {
			return nil, &CommandError{Offset: wt.start, Length: wt.end - wt.start, Message: fmt.Sprintf("\"%s\" is already set above: field %s is given once", w.name, w.field)}
		}
		used[w.field] = true
		vals := refs.values(w)
		n, v := matchValue(toks, i+1, vals)
		vt := toks[i+1]
		var value, shown string
		switch {
		case v != nil:
			value, shown = v.value, v.text
		case w.isNumber(vt.s):
			n, value, shown = 1, vt.s, vt.s
		case w.free:
			n, value, shown = 1, vt.s, vt.s
			if w.name == "for" && (strings.EqualFold(value, "none") || strings.TrimSpace(value) == "") {
				value = "" // for none / for "" — снять исполнителя, как assignee none
			}
			if w.name == "parent" {
				id, err := s.ResolveAny(ctx, vt.s)
				if err != nil || id == 0 {
					return nil, &CommandError{Offset: vt.start, Length: vt.end - vt.start, Message: fmt.Sprintf("parent: no such issue \"%s\"", vt.s), Expected: expectedOf(vals)}
				}
			}
		default:
			return nil, &CommandError{Offset: vt.start, Length: vt.end - vt.start, Message: fmt.Sprintf("%s: unknown value \"%s\"", w.name, vt.s), Expected: expectedOf(vals)}
		}
		end := toks[i+n].end
		step := CommandStep{Word: w.name, Value: shown, Field: w.field, Offset: wt.start, Length: end - wt.start}
		switch w.field {
		case "status":
			pc.In.Status = value
		case "assignee":
			a := value
			if strings.EqualFold(value, "me") {
				a = me
			}
			pc.In.Assignee = &a
		case "priority":
			pc.In.Priority = value
		case "sprint":
			pc.In.Sprint = value
		case "fix_version":
			pc.In.FixVersion = value
		case "add_labels", "remove_labels":
			tags := normTags([]string{value})
			if len(tags) == 0 {
				return nil, &CommandError{Offset: vt.start, Length: vt.end - vt.start, Message: fmt.Sprintf("%s: empty label", w.name)}
			}
			if w.field == "add_labels" {
				pc.In.AddLabels = append(pc.In.AddLabels, tags...)
			} else {
				pc.In.RemoveLabels = append(pc.In.RemoveLabels, tags...)
			}
		case "type":
			pc.In.Type = value
		case "estimate":
			n, _ := strconv.Atoi(value)
			pc.In.Estimate = &n
			step.Value = value
		case "parent":
			pc.In.Parent = FlexRef(value)
		}
		pc.Steps = append(pc.Steps, step)
		i += 1 + n
	}
	for _, a := range pc.In.AddLabels {
		for _, r := range pc.In.RemoveLabels {
			if a == r {
				for _, st := range pc.Steps {
					if st.Field == "remove_labels" && st.Value == r {
						return nil, &CommandError{Offset: st.Offset, Length: st.Length, Message: fmt.Sprintf("label %q is both added and removed", a)}
					}
				}
			}
		}
	}
	return pc, nil
}

// CommandInput — команда к набору задач.
type CommandInput struct {
	IDs          []int64
	Command      string
	Comment      string
	Author       string
	DryRun       bool
	CreateLabels bool // завести метки из tag, которых ещё нет; по умолчанию новая метка — отказ
}

// CommandResult — итог пакетной правки и разбор команды.
type CommandResult struct {
	*BulkResult
	Steps []CommandStep `json:"steps"`
}

// ApplyCommand разбирает команду и отдаёт пакетной правке BulkEdit — со всеми её правилами.
func (s *Store) ApplyCommand(ctx context.Context, in CommandInput) (*CommandResult, error) {
	pc, err := s.ParseCommand(ctx, in.Command, in.Author)
	if err != nil {
		return nil, err
	}
	bi := pc.In
	bi.IDs, bi.Comment, bi.Author, bi.DryRun, bi.CreateLabels = in.IDs, in.Comment, in.Author, in.DryRun, in.CreateLabels
	res, err := s.BulkEdit(ctx, bi)
	if err != nil {
		return nil, err
	}
	return &CommandResult{BulkResult: res, Steps: pc.Steps}, nil
}
