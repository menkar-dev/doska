package jql

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// Команда над задачами: «sprint next state in progress tag ui» — пары «слово значение».
// Разбор идёт по справочникам и отдаёт BulkInput пакетной правке: её правила, «всё или ничего»
// и пробный прогон — те же. Позиции в ошибках — в рунах, с нуля.

// CmdMax — потолок длины команды в байтах.
const CmdMax = 2000

// cmdValueWords — сколько слов подряд берёт значение с пробелами («in progress», имя спринта).
const cmdValueWords = 6

// CommandError — ошибка разбора: где и что ждали.
type CommandError struct {
	Offset   int      `json:"offset"`  // с нуля, в символах
	Length   int      `json:"length"`  // сколько символов виновато (0 — конец строки)
	Message  string   `json:"message"` // по-английски; на языке запроса — MessageIn
	Expected []string `json:"expected,omitempty"`
	Key      string   `json:"-"`
	Args     []any    `json:"-"`
}

// cmdError — ошибка разбора: что и где; Message по-английски собирается сразу.
func cmdError(offset, length int, expected []string, key string, a ...any) *CommandError {
	e := &CommandError{Offset: offset, Length: length, Expected: expected, Key: key, Args: a}
	e.Message = e.MessageIn(i18n.LangEN)
	return e
}

// MessageIn — что не так, на языке запроса.
func (e *CommandError) MessageIn(lang string) string { return i18n.MsgText(lang, e.Key, e.Args) }

func (e *CommandError) Error() string { return e.Text(i18n.LangEN) }

// Text — позиция, причина и ожидаемое на языке запроса.
func (e *CommandError) Text(lang string) string {
	s := i18n.Tr(lang, "err.cmd.pos", e.Offset+1, e.MessageIn(lang))
	if len(e.Expected) > 0 {
		s += i18n.Tr(lang, "err.cmd.expected", strings.Join(e.Expected, ", "))
	}
	return s
}

func (e *CommandError) Code() string { return e.Key }

func (e *CommandError) Unwrap() error { return i18n.ErrInvalid }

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
	named    bool // hint — имя процесса, не переводится
}

// CmdWord — слово грамматики §4.4.
type CmdWord struct {
	Name    string `json:"-"`
	Field   string `json:"-"` // поле пакетной правки
	Hint    string `json:"-"`
	free    bool   // значение вне справочника принимается одним словом (метка, исполнитель)
	numeric bool   // число принимается как есть (номер спринта, релиза)
	Pos     int    `json:"-"` // место слова в списке подсказок
}

func CmdWordOf(s string) *CmdWord {
	for i := range CmdWords {
		if strings.EqualFold(CmdWords[i].Name, s) {
			return &CmdWords[i]
		}
	}
	return nil
}

func cmdWordNames() []string {
	out := make([]string, len(CmdWords))
	for i, w := range CmdWords {
		out[i] = w.Name
	}
	return out
}

func (w *CmdWord) isNumber(s string) bool {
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

func loadCmdRefs(ctx context.Context, s *store.Store) (*cmdRefs, error) {
	r := &cmdRefs{}
	counts, err := countBy(ctx, s, `SELECT status, COUNT(*) FROM tasks GROUP BY status`)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT ws.key, ws.label, ws.category, ws.color, w.name
		FROM workflow_statuses ws
		JOIN workflows w ON w.id = ws.workflow_id
		ORDER BY w.id, ws.pos
								   `)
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
		r.statuses = append(r.statuses, cmdVal{text: label, accept: []string{label, key, strings.ReplaceAll(key, "_", " ")}, value: key, category: cat, color: color, hint: wf, named: true, count: PtrCount(counts[key])})
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if err := cmdQuery(ctx, s, `SELECT s.name, s.state FROM sprints s
		ORDER BY CASE s.state WHEN 'active' THEN 0 WHEN 'planned' THEN 1 ELSE 2 END, s.id DESC`, nil, func(a, b string) {
		r.sprints = append(r.sprints, cmdVal{text: a, accept: []string{a}, value: a, category: "sprint", hint: b})
	}); err != nil {
		return nil, err
	}
	if err := cmdQuery(ctx, s, `SELECT name, MIN(status) FROM versions` + store.VersionVis2(ctx) + ` GROUP BY name ORDER BY MIN(status) DESC, MAX(id) DESC`, nil, func(a, b string) {
		r.versions = append(r.versions, cmdVal{text: a, accept: []string{a}, value: a, category: "release", hint: b})
	}); err != nil {
		return nil, err
	}
	if err := cmdQuery(ctx, s, `SELECT assignee, COUNT(*) FROM tasks WHERE assignee <> ''`+store.AndVis(ctx, "project")+` GROUP BY assignee ORDER BY COUNT(*) DESC, assignee`, nil, func(a, n string) {
		c, _ := strconv.Atoi(n)
		v := cmdVal{text: a, accept: []string{a}, value: a, category: "assignee", count: PtrCount(c), hint: "agent"}
		if a == store.Owner {
			v.hint = "owner"
		}
		r.assignees = append(r.assignees, v)
	}); err != nil {
		return nil, err
	}
	if err := cmdQuery(ctx, s, `SELECT l.key, l.color || '|' || COUNT(g.task_id) FROM labels l LEFT JOIN task_tags g ON g.tag = l.key`+store.AndVisTags(ctx)+`
		GROUP BY l.key ORDER BY COUNT(g.task_id) DESC, l.key`, nil, func(a, b string) {
		color, n, _ := strings.Cut(b, "|")
		c, _ := strconv.Atoi(n)
		r.labels = append(r.labels, cmdVal{text: a, accept: []string{a}, value: a, category: "label", color: color, count: PtrCount(c)})
	}); err != nil {
		return nil, err
	}
	epicVis, epicArgs := store.VisSQL(ctx, "t.project")
	if epicVis != "" {
		epicVis = " AND " + epicVis
	}
	if err := cmdQuery(ctx, s, `SELECT COALESCE(p.prefix || '-' || t.seq, '#' || t.id), t.title FROM tasks t
		LEFT JOIN projects p ON p.key = t.project WHERE t.type = 'epic'`+epicVis+` ORDER BY t.updated_at DESC, t.id DESC LIMIT 40`, epicArgs, func(a, b string) {
		r.epics = append(r.epics, cmdVal{text: a, accept: []string{a}, value: a, category: "issue", hint: b})
	}); err != nil {
		return nil, err
	}
	return r, nil
}

// cmdQuery читает пары столбцов (второй приводится к строке).
func cmdQuery(ctx context.Context, s *store.Store, q string, args []any, each func(a, b string)) error {
	rows, err := s.DB.QueryContext(ctx, q, args...)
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
func (r *cmdRefs) values(w *CmdWord) []cmdVal {
	switch w.Name {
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
		for _, t := range store.TaskTypes {
			out = append(out, staticVal(t.Key, t.Key, t.Label, t.Label, i18n.Tr(i18n.LangRU, "type."+t.Key)))
		}
		return out
	case "estimate":
		out := []cmdVal{staticVal("none", "0", "Clear the estimate")}
		for _, p := range store.PointScale {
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
	In    store.BulkInput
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
func ParseCommand(ctx context.Context, s *store.Store, text, author string) (*ParsedCommand, error) {
	refs, err := loadCmdRefs(ctx, s)
	if err != nil {
		return nil, err
	}
	return parseCommandWith(ctx, s, refs, text, author)
}

func parseCommandWith(ctx context.Context, s *store.Store, refs *cmdRefs, text, author string) (*ParsedCommand, error) {
	if len(text) > CmdMax {
		return nil, i18n.Invalid("err.cmd.too_long", CmdMax)
	}
	rs := []rune(text)
	toks := scanCommand(rs)
	if len(toks) == 0 {
		return nil, cmdError(0, 0, cmdWordNames(), "err.cmd.empty")
	}
	me := store.NormAssignee(author)
	if strings.TrimSpace(author) == "" {
		me = store.Owner
	}
	pc := &ParsedCommand{}
	used := map[string]bool{}
	for i := 0; i < len(toks); {
		wt := toks[i]
		w := CmdWordOf(wt.s)
		if w == nil || wt.quoted {
			return nil, cmdError(wt.start, wt.end-wt.start, cmdWordNames(), "err.cmd.unknown_word", wt.s)
		}
		if i+1 >= len(toks) {
			return nil, cmdError(len(rs), 0, expectedOf(refs.values(w)), "err.cmd.need_value", w.Name)
		}
		// Одно поле — одно слово; метки копятся, for и assignee — оба про исполнителя.
		if w.Field != "add_labels" && w.Field != "remove_labels" && used[w.Field] {
			return nil, cmdError(wt.start, wt.end-wt.start, nil, "err.cmd.already_set", w.Name, w.Field)
		}
		used[w.Field] = true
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
			if w.Name == "for" && (strings.EqualFold(value, "none") || strings.TrimSpace(value) == "") {
				value = "" // for none / for "" — снять исполнителя, как assignee none
			}
			if w.Name == "parent" {
				id, err := s.ResolveAny(ctx, vt.s)
				if err != nil || id == 0 {
					return nil, cmdError(vt.start, vt.end-vt.start, expectedOf(vals), "err.cmd.no_parent", vt.s)
				}
			}
		default:
			return nil, cmdError(vt.start, vt.end-vt.start, expectedOf(vals), "err.cmd.unknown_value", w.Name, vt.s)
		}
		end := toks[i+n].end
		step := CommandStep{Word: w.Name, Value: shown, Field: w.Field, Offset: wt.start, Length: end - wt.start}
		switch w.Field {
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
			tags := issue.NormTags([]string{value})
			if len(tags) == 0 {
				return nil, cmdError(vt.start, vt.end-vt.start, nil, "err.cmd.empty_label", w.Name)
			}
			if w.Field == "add_labels" {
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
			pc.In.Parent = store.FlexRef(value)
		}
		pc.Steps = append(pc.Steps, step)
		i += 1 + n
	}
	for _, a := range pc.In.AddLabels {
		for _, r := range pc.In.RemoveLabels {
			if a == r {
				for _, st := range pc.Steps {
					if st.Field == "remove_labels" && st.Value == r {
						return nil, cmdError(st.Offset, st.Length, nil, "err.bulk.label_both", a)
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
	AckWarnings  bool
}

// CommandResult — итог пакетной правки и разбор команды.
type CommandResult struct {
	*store.BulkResult
	Steps []CommandStep `json:"steps"`
}

// ApplyCommand разбирает команду и отдаёт пакетной правке bulk — со всеми её правилами.
func ApplyCommand(ctx context.Context, s *store.Store, in CommandInput, bulk func(context.Context, store.BulkInput) (*store.BulkResult, error)) (*CommandResult, error) {
	pc, err := ParseCommand(ctx, s, in.Command, in.Author)
	if err != nil {
		return nil, err
	}
	bi := pc.In
	bi.IDs, bi.Comment, bi.Author, bi.DryRun, bi.CreateLabels, bi.AckWarnings = in.IDs, in.Comment, in.Author, in.DryRun, in.CreateLabels, in.AckWarnings
	res, err := bulk(ctx, bi)
	if err != nil {
		return nil, err
	}
	return &CommandResult{BulkResult: res, Steps: pc.Steps}, nil
}
