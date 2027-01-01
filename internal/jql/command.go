package jql

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"unicode"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// Positions in errors are in runes, from 0.

const CmdMax = 2000

// most words of a value with spaces, such as "in progress" or a sprint name
const cmdValueWords = 6

type CommandError struct {
	Offset   int      `json:"offset"` // from 0, in characters
	Length   int      `json:"length"`
	Message  string   `json:"message"`
	Expected []string `json:"expected,omitempty"`
	Key      string   `json:"-"`
	Args     []any    `json:"-"`
}

func cmdError(offset, length int, expected []string, key string, a ...any) *CommandError {
	e := &CommandError{Offset: offset, Length: length, Expected: expected, Key: key, Args: a}
	e.Message = e.MessageIn(i18n.LangEN)
	return e
}

func (e *CommandError) MessageIn(lang string) string { return i18n.MsgText(lang, e.Key, e.Args) }

func (e *CommandError) Error() string { return e.Text(i18n.LangEN) }

func (e *CommandError) Text(lang string) string {
	s := i18n.Tr(lang, "err.cmd.pos", e.Offset+1, e.MessageIn(lang))
	if len(e.Expected) > 0 {
		s += i18n.Tr(lang, "err.cmd.expected", strings.Join(e.Expected, ", "))
	}
	return s
}

func (e *CommandError) Code() string { return e.Key }

func (e *CommandError) Unwrap() error { return i18n.ErrInvalid }

// [start, end) in characters
type cmdTok struct {
	s      string
	start  int
	end    int
	quoted bool
	open   bool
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

type cmdVal struct {
	text     string
	accept   []string // ignoring case, text included
	value    string
	category string
	hint     string
	color    string
	count    *int
	named    bool // a workflow name, not translated
}

type CmdWord struct {
	Name    string `json:"-"`
	Field   string `json:"-"` // bulk edit field
	Hint    string `json:"-"`
	free    bool
	numeric bool
	Pos     int `json:"-"`
	custom  *issue.FieldDef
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

type cmdRefs struct {
	statuses  []cmdVal
	sprints   []cmdVal
	versions  []cmdVal
	assignees []cmdVal
	labels    []cmdVal
	types     issue.Types
	epics     []cmdVal
	custom    []issue.FieldDef
}

// word is a system word, else a custom field by key or name; only a custom name may be quoted.
func (r *cmdRefs) word(t cmdTok) *CmdWord {
	if !t.quoted {
		if w := CmdWordOf(t.s); w != nil {
			return w
		}
	}
	d := findCustom(r.custom, t.s)
	if d == nil {
		return nil
	}
	return &CmdWord{Name: d.Name, Field: d.Key, custom: d, free: d.Type != issue.TypeSelect && d.Type != issue.TypeMultiselect}
}

func (r *cmdRefs) words() []string {
	out := cmdWordNames()
	for _, d := range r.custom {
		out = append(out, d.Key)
	}
	return out
}

func (g *Suggester) loadCmdRefs(ctx context.Context) (*cmdRefs, error) {
	r := &cmdRefs{}
	var err error
	if r.custom, err = g.customFields(ctx); err != nil {
		return nil, err
	}
	counts, err := g.repo.TaskCounts(ctx, issue.CountByStatus)
	if err != nil {
		return nil, err
	}
	sts, err := g.repo.Statuses(ctx, nil)
	if err != nil {
		return nil, err
	}
	seen := map[string]int{}
	for _, st := range sts {
		if i, ok := seen[st.Key]; ok {
			if !strings.Contains(r.statuses[i].hint, st.Workflow) {
				r.statuses[i].hint += ", " + st.Workflow
			}
			continue
		}
		seen[st.Key] = len(r.statuses)
		r.statuses = append(r.statuses, cmdVal{text: st.Label, accept: []string{st.Label, st.Key, strings.ReplaceAll(st.Key, "_", " ")}, value: st.Key, category: st.Category, color: st.Color, hint: st.Workflow, named: true, count: PtrCount(counts[st.Key])})
	}

	sps, err := g.repo.SprintNames(ctx)
	if err != nil {
		return nil, err
	}
	for _, sp := range sps {
		r.sprints = append(r.sprints, cmdVal{text: sp.Name, accept: []string{sp.Name}, value: sp.Name, category: "sprint", hint: sp.State})
	}
	vs, err := g.repo.VersionNames(ctx)
	if err != nil {
		return nil, err
	}
	for _, v := range vs {
		r.versions = append(r.versions, cmdVal{text: v.Name, accept: []string{v.Name}, value: v.Name, category: "release", hint: v.Status})
	}
	as, err := g.repo.Assignees(ctx, false)
	if err != nil {
		return nil, err
	}
	for _, a := range as {
		v := cmdVal{text: a.Name, accept: []string{a.Name}, value: a.Name, category: "assignee", count: PtrCount(a.Tasks), hint: assigneeHint(a)}
		if a.Display != "" {
			v.accept = append(v.accept, a.Display)
		}
		r.assignees = append(r.assignees, v)
	}
	if r.types, err = g.repo.Types(ctx); err != nil {
		return nil, err
	}
	ls, err := g.repo.Labels(ctx, false)
	if err != nil {
		return nil, err
	}
	for _, l := range ls {
		r.labels = append(r.labels, cmdVal{text: l.Key, accept: []string{l.Key}, value: l.Key, category: "label", color: l.Color, count: PtrCount(l.Tasks)})
	}
	es, err := g.repo.Issues(ctx, true)
	if err != nil {
		return nil, err
	}
	for _, e := range es {
		r.epics = append(r.epics, cmdVal{text: e.Key, accept: []string{e.Key}, value: e.Key, category: "issue", hint: e.Title})
	}
	return r, nil
}

func staticVal(text, value, hint string, accept ...string) cmdVal {
	return cmdVal{text: text, value: value, hint: hint, accept: append([]string{text}, accept...)}
}

func (r *cmdRefs) customValues(d *issue.FieldDef) []cmdVal {
	none := staticVal("none", "", "Clear the value")
	switch d.Type {
	case issue.TypeSelect, issue.TypeMultiselect:
		out := []cmdVal{none}
		for _, o := range d.Config.Options {
			if !o.Archived {
				out = append(out, cmdVal{text: o.Name, accept: []string{o.Name, o.ID}, value: o.ID, color: o.Color, named: true})
			}
		}
		return out
	case issue.TypeUser:
		return append([]cmdVal{staticVal("me", "me", "You"), none}, r.assignees...)
	}
	return []cmdVal{none}
}

func (r *cmdRefs) values(w *CmdWord) []cmdVal {
	if w.custom != nil {
		return r.customValues(w.custom)
	}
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
			staticVal("current", "active", "The running sprint"), staticVal("next", "next", "The next sprint, created or not"),
			staticVal("backlog", "backlog", "Take out of the sprint"),
		}, r.sprints...)
	case "version":
		return append([]cmdVal{staticVal("none", "none", "Clear the release")}, r.versions...)
	case "tag", "untag":
		return r.labels
	case "type":
		var out []cmdVal
		for _, t := range r.types {
			if t.Archived {
				continue
			}
			words := append([]string{t.Label, t.Name(i18n.LangRU), t.Name(i18n.LangKK)}, t.Aliases...)
			out = append(out, staticVal(t.Key, t.Key, t.Label, words...))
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
		// Epics are only hints; the parser checks any issue key directly.
		return append([]cmdVal{staticVal("none", "none", "Clear the parent")}, r.epics...)
	}
	return nil
}

// The longest match wins; a quoted value is never joined with its neighbours.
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

type CommandStep struct {
	Word   string `json:"word"`
	Value  string `json:"value"`
	Field  string `json:"field"`
	Offset int    `json:"offset"`
	Length int    `json:"length"`
}

// without the issues, the author and the comment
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

// author is who "me" means; empty means owner.
func (g *Suggester) ParseCommand(ctx context.Context, text, author string) (*ParsedCommand, error) {
	refs, err := g.loadCmdRefs(ctx)
	if err != nil {
		return nil, err
	}
	return g.parseCommandWith(ctx, refs, text, author)
}

func (g *Suggester) parseCommandWith(ctx context.Context, refs *cmdRefs, text, author string) (*ParsedCommand, error) {
	if len(text) > CmdMax {
		return nil, i18n.Invalid("err.cmd.too_long", CmdMax)
	}
	rs := []rune(text)
	toks := scanCommand(rs)
	if len(toks) == 0 {
		return nil, cmdError(0, 0, refs.words(), "err.cmd.empty")
	}
	me := store.NormAssignee(author)
	if strings.TrimSpace(author) == "" {
		me = store.Owner()
	}
	if self := issue.Me(ctx); self.UserID != 0 {
		me = self.Author
	}
	pc := &ParsedCommand{}
	used := map[string]bool{}
	for i := 0; i < len(toks); {
		wt := toks[i]
		w := refs.word(wt)
		if w == nil {
			return nil, cmdError(wt.start, wt.end-wt.start, refs.words(), "err.cmd.unknown_word", wt.s)
		}
		if i+1 >= len(toks) {
			return nil, cmdError(len(rs), 0, expectedOf(refs.values(w)), "err.cmd.need_value", w.Name)
		}
		// Labels accumulate; for and assignee both set the assignee.
		if w.Field != "add_labels" && w.Field != "remove_labels" && used[w.Field] {
			return nil, cmdError(wt.start, wt.end-wt.start, nil, "err.cmd.already_set", w.Name, w.Field)
		}
		used[w.Field] = true
		vals := refs.values(w)
		n, v := matchValue(toks, i+1, vals)
		vt := toks[i+1]
		var value, shown string
		var list []string // of a multiselect written as a,b
		if v == nil && w.custom != nil && w.custom.Type == issue.TypeMultiselect {
			for _, part := range strings.Split(vt.s, ",") {
				if o, ok := w.custom.Option(strings.TrimSpace(part)); ok && !o.Archived {
					list = append(list, o.ID)
				} else {
					list = nil
					break
				}
			}
		}
		// a quoted value of a free custom field is taken as written: "none" is a text too
		if w.custom != nil && w.free && vt.quoted {
			v = nil
		}
		switch {
		case list != nil:
			n, value, shown = 1, vt.s, vt.s
		case v != nil:
			value, shown = v.value, v.text
		case w.isNumber(vt.s):
			n, value, shown = 1, vt.s, vt.s
		case w.free:
			n, value, shown = 1, vt.s, vt.s
			if w.Name == "for" && (strings.EqualFold(value, "none") || strings.TrimSpace(value) == "") {
				value = "" // like assignee none
			}
			if w.Name == "parent" {
				id, err := g.tasks.ResolveAny(ctx, vt.s)
				if err != nil || id == 0 {
					return nil, cmdError(vt.start, vt.end-vt.start, expectedOf(vals), "err.cmd.no_parent", vt.s)
				}
			}
		default:
			return nil, cmdError(vt.start, vt.end-vt.start, expectedOf(vals), "err.cmd.unknown_value", w.Name, vt.s)
		}
		end := toks[i+n].end
		step := CommandStep{Word: w.Name, Value: shown, Field: w.Field, Offset: wt.start, Length: end - wt.start}
		if d := w.custom; d != nil {
			var raw any = value
			switch {
			case d.Type == issue.TypeMultiselect && list != nil:
				raw = list
			case d.Type == issue.TypeMultiselect && value != "":
				raw = []string{value}
			case d.Type == issue.TypeUser && strings.EqualFold(value, "me"):
				raw = me
			}
			b, err := json.Marshal(raw)
			if err != nil {
				return nil, err
			}
			if pc.In.Fields == nil {
				pc.In.Fields = map[string]json.RawMessage{}
			}
			pc.In.Fields[d.Key] = b
		}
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

type CommandInput struct {
	IDs          []int64
	Command      string
	Comment      string
	Author       string
	DryRun       bool
	CreateLabels bool // a new label is refused by default
	AckWarnings  bool
}

type CommandResult struct {
	*store.BulkResult
	Steps []CommandStep `json:"steps"`
}

func (g *Suggester) ApplyCommand(ctx context.Context, in CommandInput, bulk func(context.Context, store.BulkInput) (*store.BulkResult, error)) (*CommandResult, error) {
	pc, err := g.ParseCommand(ctx, in.Command, in.Author)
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
