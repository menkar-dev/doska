package extension

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/luarule"
	"github.com/menkar-dev/doska/internal/nearest"
)

// Check is one doska.validate as the board keeps it. A list means any of its values, an empty one asks for nothing. A
// value "@settings.key" or "@who" is put in when the check is asked.
type Check struct {
	Name     string           `json:"name"`
	Event    []string         `json:"event"`
	From     []StatusIs       `json:"from,omitempty"`
	To       []StatusIs       `json:"to,omitempty"`
	Why      []string         `json:"why,omitempty"`
	Type     []string         `json:"type,omitempty"`
	Priority []string         `json:"priority,omitempty"`
	Label    []string         `json:"label,omitempty"`
	Assignee []string         `json:"assignee,omitempty"`
	Settings map[string][]any `json:"settings,omitempty"`
	Need     *Need            `json:"need,omitempty"`
	Run      bool             `json:"run,omitempty"` // the function of the script answers
	Answer   string           `json:"answer,omitempty"`
	Say      string           `json:"say,omitempty"`
}

// StatusIs has one of the two.
type StatusIs struct {
	Key      string `json:"key,omitempty"`
	Category string `json:"category,omitempty"`
}

// Need is nil in a check that answers every time.
type Need struct {
	Estimate    []string `json:"estimate,omitempty"`
	Assignee    []string `json:"assignee,omitempty"`
	Anybody     bool     `json:"anybody,omitempty"` // assignee = true
	Label       []string `json:"label,omitempty"`
	Checklist   []string `json:"checklist,omitempty"`
	PullRequest []string `json:"pull_request,omitempty"` // states
	Tests       []string `json:"tests,omitempty"`
	Subtasks    bool     `json:"subtasks,omitempty"` // closed
	Comment     bool     `json:"comment,omitempty"`
}

// Rules is what a package registers.
type Rules struct {
	Status bool    // doska.rule.status
	Checks []Check // in the order of the script
}

// NeedsScript: something in the package is answered by a function.
func (r Rules) NeedsScript() bool {
	return r.Status || slices.ContainsFunc(r.Checks, func(c Check) bool { return c.Run })
}

// Asks tells whether something of the package is asked at the event.
func (r Rules) Asks(event string) bool {
	return r.Status && event == luaapi.EventStatus ||
		slices.ContainsFunc(r.Checks, func(c Check) bool { return slices.Contains(c.Event, event) })
}

// A table has no limit of time: every check is asked about every issue of a bulk edit while the board waits.
const (
	MaxChecks = 100
	MaxValues = 100
)

const storedForm = 1

type storedRules struct {
	Form   int     `json:"form"`
	Status bool    `json:"status,omitempty"`
	Checks []Check `json:"checks,omitempty"`
}

// Stored is the text the board keeps with the version of the package.
func (r Rules) Stored() string {
	b, err := json.Marshal(storedRules{storedForm, r.Status, r.Checks})
	if err != nil {
		return ""
	}
	return string(b)
}

// ReadStored is false for a version installed before the tables were kept, and for a form this board does not know.
func ReadStored(text string) (Rules, bool) {
	var s storedRules
	if text == "" || json.Unmarshal([]byte(text), &s) != nil || s.Form != storedForm {
		return Rules{}, false
	}
	return Rules{s.Status, s.Checks}, true
}

var checkNameRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,39}$`)

// rules reads what a compiled package registered. A mistake is named with its file and line.
func (p *Package) rules(prog *luarule.Program) (Rules, error) {
	out := Rules{Status: prog.HasStatusRule()}
	tables := prog.Tables()
	if out.Status && !slices.Contains(p.Points, luaapi.RuleStatus) {
		return out, i18n.Invalid("err.ext.check.point", mainFile, "doska."+luaapi.RuleStatus, luaapi.RuleStatus)
	}
	for i, t := range tables {
		r := &reader{pkg: p, table: t}
		switch {
		case i == MaxChecks:
			return out, i18n.Invalid("err.ext.check.many", r.place(), MaxChecks)
		case !slices.Contains(p.Points, luaapi.Validate):
			return out, i18n.Invalid("err.ext.check.point", r.place(), "doska."+luaapi.Validate, luaapi.Validate)
		case strings.Contains(t.Name, "."):
			return out, i18n.Invalid("err.ext.check.dot", r.place(), printable(t.Name, 60))
		case !checkNameRe.MatchString(t.Name):
			return out, i18n.Invalid("err.ext.check.name", r.place(), printable(t.Name, 60))
		case slices.ContainsFunc(out.Checks, func(c Check) bool { return c.Name == t.Name }):
			return out, i18n.Invalid("err.ext.check.twice", r.place(), t.Name)
		}
		c, err := r.check()
		if err != nil {
			return out, err
		}
		out.Checks = append(out.Checks, c)
	}
	return out, nil
}

// reader holds one table against its description.
type reader struct {
	pkg   *Package
	table luarule.Table
}

// place is where the word stands, or the call itself.
func (r *reader) place(at ...string) string {
	line := r.table.Line
	if f, ok := r.pkg.file(r.table.File); ok && len(at) > 0 {
		line = luarule.Place(luarule.File{Name: f.Name, Source: []byte(f.Text)}, line, at...)
	}
	return fmt.Sprintf("%s:%d", r.table.File, line)
}

func dotted(at []string) string { return strings.Join(at, ".") }

// unknown names the nearest right word, or all of them when nothing is near.
func (r *reader) unknown(says misses, word string, words []string, at ...string) error {
	word = printable(word, 40)
	if near := nearest.Words(word, words, 1); len(near) > 0 {
		return i18n.NewMsg(i18n.ErrInvalid, says.near.Key, []any{r.place(at...), word, near[0]})
	}
	return i18n.NewMsg(i18n.ErrInvalid, says.none.Key, []any{r.place(at...), word, strings.Join(quoted(words), ", ")})
}

type misses struct{ none, near i18n.K }

var (
	missWord    = misses{i18n.Key("err.ext.check.word"), i18n.Key("err.ext.check.word_near")}
	missValue   = misses{i18n.Key("err.ext.check.value"), i18n.Key("err.ext.check.value_near")}
	missSetting = misses{i18n.Key("err.ext.check.setting"), i18n.Key("err.ext.check.setting_near")}
)

func quoted(words []string) []string {
	if len(words) == 0 {
		return []string{"—"}
	}
	out := make([]string, len(words))
	for i, w := range words {
		if out[i] = w; w == "" {
			out[i] = `""`
		}
	}
	return out
}

func (r *reader) wrong(typ string, at ...string) error {
	return i18n.Invalid("err.ext.check.type", r.place(at...), dotted(at), typ)
}

func (r *reader) tooLong(at ...string) error {
	return i18n.Invalid("err.ext.check.long", r.place(at...), dotted(at), MaxValues)
}

// words refuses what the class does not have.
func (r *reader) words(m map[string]any, class string, at ...string) error {
	c, _ := luaapi.Find(class)
	var known []string
	for _, f := range c.Fields {
		known = append(known, f.Name)
	}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if !slices.Contains(known, k) {
			return r.unknown(missWord, k, known, append(slices.Clone(at), k)...)
		}
	}
	return nil
}

func (r *reader) check() (Check, error) {
	m, c := r.table.Words, Check{Name: r.table.Name, Run: r.table.Func}
	if err := r.words(m, luaapi.ClassCheck); err != nil {
		return c, err
	}
	if _, ok := m[luaapi.WordRun]; ok {
		return c, r.wrong("function(e) ... end", luaapi.WordRun)
	}
	var err error
	if _, ok := m["event"]; !ok {
		return c, i18n.Invalid("err.ext.check.missing", r.place(), "event")
	}
	for _, x := range []struct {
		word, values string
		into         *[]string
		refs         bool // a setting may give it
	}{
		{"event", luaapi.ValuesEvent, &c.Event, false},
		{"why", luaapi.ValuesWhy, &c.Why, false},
		{"type", luaapi.ValuesType, &c.Type, true},
		{"priority", luaapi.ValuesPriority, &c.Priority, true},
		{"label", "", &c.Label, true},
		{"assignee", "", &c.Assignee, true},
	} {
		if *x.into, err = r.texts(m, x.values, x.refs, x.word); err != nil {
			return c, err
		}
	}
	if len(c.Why) > 0 && !slices.Contains(c.Event, luaapi.EventSprintLeave) {
		return c, i18n.Invalid("err.ext.check.extra", r.place("why"), "why", `event = "`+luaapi.EventSprintLeave+`"`)
	}
	if c.From, err = r.statuses(m, "from"); err != nil {
		return c, err
	}
	if c.To, err = r.statuses(m, "to"); err != nil {
		return c, err
	}
	if c.Settings, err = r.settings(m); err != nil {
		return c, err
	}
	return c, r.answer(m, &c)
}

// answer reads the second half of the table: need, stop or run, and what is said.
func (r *reader) answer(m map[string]any, c *Check) error {
	need, hasNeed := m[luaapi.WordNeed]
	stop, hasStop := m[luaapi.WordStop]
	if hasStop && stop != true {
		return r.wrong("true", luaapi.WordStop)
	}
	n := 0
	for _, has := range []bool{hasNeed, hasStop, c.Run} {
		if has {
			n++
		}
	}
	if n != 1 {
		return i18n.Invalid("err.ext.check.one_of", r.place(), "need, stop, run")
	}
	if c.Run {
		for _, w := range []string{luaapi.WordAnswer, luaapi.WordSay} {
			if _, ok := m[w]; ok {
				return i18n.Invalid("err.ext.check.extra", r.place(w), w, "need, stop")
			}
		}
		return nil
	}
	if hasNeed {
		var err error
		if c.Need, err = r.need(need); err != nil {
			return err
		}
	}
	c.Answer = luaapi.AnswerRefuse
	if v, ok := m[luaapi.WordAnswer]; ok {
		s, isText := v.(string)
		if !isText {
			return r.wrong("string", luaapi.WordAnswer)
		}
		if key, ref := strings.CutPrefix(s, luaapi.RefSetting); ref {
			x, err := r.setting(key, luaapi.WordAnswer)
			if err != nil {
				return err
			}
			for _, o := range x.Options {
				if o != luaapi.AnswerRefuse && o != luaapi.AnswerWarn && o != luaapi.AnswerPass {
					return i18n.Invalid("err.ext.check.answer", r.place(luaapi.WordAnswer), key)
				}
			}
			if x.Type != luaapi.SettingChoice {
				return i18n.Invalid("err.ext.check.answer", r.place(luaapi.WordAnswer), key)
			}
		} else if values := luaapi.ValueSets[luaapi.ValuesAnswer]; !slices.Contains(values, s) {
			return r.unknown(missValue, s, values, luaapi.WordAnswer)
		}
		c.Answer = s
	}
	v, ok := m[luaapi.WordSay]
	if !ok {
		return i18n.Invalid("err.ext.check.missing", r.place(), luaapi.WordSay)
	}
	say, isText := v.(string)
	if say = luarule.Clean(say); !isText || say == "" {
		return r.wrong("string", luaapi.WordSay)
	}
	for _, x := range placeRe.FindAllStringSubmatch(say, -1) {
		if key, ok := strings.CutPrefix(x[1], luaapi.PlaceSetting); ok {
			if _, err := r.setting(key, luaapi.WordSay); err != nil {
				return err
			}
		} else if !slices.Contains(luaapi.Places, x[1]) {
			return r.unknown(missValue, x[1], luaapi.Places, luaapi.WordSay)
		}
	}
	c.Say = say
	return nil
}

var placeRe = regexp.MustCompile(`\{([a-z][a-z0-9_.]*)\}`)

func (r *reader) need(v any) (*Need, error) {
	m, ok := v.(map[string]any)
	if !ok || len(m) == 0 {
		return nil, r.wrong("{ word = value }", luaapi.WordNeed)
	}
	if err := r.words(m, "doska.Need", luaapi.WordNeed); err != nil {
		return nil, err
	}
	n := &Need{}
	yes := func(word string, all []string, into *[]string) bool {
		if m[word] == true {
			*into = all
			delete(m, word)
			return true
		}
		return false
	}
	m = maps.Clone(m)
	yes("estimate", luaapi.ValueSets[luaapi.ValuesEstimate], &n.Estimate)
	yes("pull_request", luaapi.ValueSets[luaapi.ValuesPull], &n.PullRequest)
	n.Anybody = yes("assignee", nil, &n.Assignee)
	for _, x := range []struct {
		word, values string
		into         *[]string
		refs         bool
	}{
		{"estimate", luaapi.ValuesEstimate, &n.Estimate, false},
		{"assignee", "", &n.Assignee, true},
		{"label", "", &n.Label, true},
		{"checklist", luaapi.ValuesList, &n.Checklist, false},
		{"pull_request", luaapi.ValuesPull, &n.PullRequest, false},
		{"tests", luaapi.ValuesTests, &n.Tests, false},
	} {
		if _, ok := m[x.word]; !ok {
			continue
		}
		var err error
		if *x.into, err = r.texts(m, x.values, x.refs, luaapi.WordNeed, x.word); err != nil {
			return nil, err
		}
	}
	if v, ok := m["subtasks"]; ok {
		if v != "closed" {
			return nil, r.wrong(`"closed"`, luaapi.WordNeed, "subtasks")
		}
		n.Subtasks = true
	}
	if v, ok := m["comment"]; ok {
		if v != true {
			return nil, r.wrong("true", luaapi.WordNeed, "comment")
		}
		n.Comment = true
	}
	return n, nil
}

// texts reads a text or a list of them under the last word of at.
func (r *reader) texts(m map[string]any, values string, refs bool, at ...string) ([]string, error) {
	v, ok := m[at[len(at)-1]]
	if !ok {
		return nil, nil
	}
	list, isList := v.([]any)
	if !isList {
		list = []any{v}
	}
	if len(list) > MaxValues {
		return nil, r.tooLong(at...)
	}
	var out []string
	for _, x := range list {
		s, ok := x.(string)
		if !ok || s == "" && values != luaapi.ValuesTests {
			return nil, r.wrong("string | { string, ... }", at...)
		}
		switch {
		case refs && strings.HasPrefix(s, "@"):
			if err := r.ref(s, at...); err != nil {
				return nil, err
			}
		case values != "" && !slices.Contains(luaapi.ValueSets[values], s) && !(values == luaapi.ValuesType && (r.pkg.AnyTypes || slices.Contains(r.pkg.Types, s))):
			return nil, r.unknown(missValue, s, luaapi.ValueSets[values], at...)
		}
		out = append(out, s)
	}
	return out, nil
}

// ref checks a value that starts with @; only an assignee may be the one who makes the change.
func (r *reader) ref(s string, at ...string) error {
	words := []string{luaapi.RefSetting + "key"}
	if at[len(at)-1] == "assignee" {
		if s == luaapi.RefWho {
			return nil
		}
		words = append(words, luaapi.RefWho)
	}
	key, ok := strings.CutPrefix(s, luaapi.RefSetting)
	if !ok {
		return r.unknown(missValue, s, words, at...)
	}
	x, err := r.setting(key, at...)
	if err == nil && x.Type != luaapi.SettingText && x.Type != luaapi.SettingChoice {
		return i18n.Invalid("err.ext.check.setting_type", r.place(at...), key, luaapi.SettingText+", "+luaapi.SettingChoice)
	}
	return err
}

func (r *reader) setting(key string, at ...string) (Setting, error) {
	var keys []string
	for _, s := range r.pkg.Settings {
		if s.Key == key {
			return s, nil
		}
		keys = append(keys, s.Key)
	}
	return Setting{}, r.unknown(missSetting, key, keys, at...)
}

func (r *reader) statuses(m map[string]any, word string) ([]StatusIs, error) {
	v, ok := m[word]
	if !ok {
		return nil, nil
	}
	list, isList := v.([]any)
	if !isList {
		list = []any{v}
	}
	if len(list) > MaxValues {
		return nil, r.tooLong(word)
	}
	var out []StatusIs
	for _, x := range list {
		switch x := x.(type) {
		case string:
			if x == "" {
				return nil, r.wrong(statusType, word)
			}
			if strings.HasPrefix(x, "@") {
				if err := r.ref(x, word); err != nil {
					return nil, err
				}
			}
			out = append(out, StatusIs{Key: x})
		case map[string]any:
			if err := r.words(x, "doska.StatusIs", word); err != nil {
				return nil, err
			}
			got, err := r.texts(x, luaapi.ValuesCategory, false, word, "category")
			if err != nil {
				return nil, err
			}
			if len(got) == 0 {
				return nil, r.wrong(statusType, word)
			}
			for _, c := range got {
				out = append(out, StatusIs{Category: c})
			}
		default:
			return nil, r.wrong(statusType, word)
		}
	}
	return out, nil
}

const statusType = `"key" | { category = "done" } | { ... }`

func (r *reader) settings(m map[string]any) (map[string][]any, error) {
	v, ok := m[luaapi.WordSettings]
	if !ok {
		return nil, nil
	}
	given, ok := v.(map[string]any)
	if !ok || len(given) == 0 {
		return nil, r.wrong("{ key = value }", luaapi.WordSettings)
	}
	out := map[string][]any{}
	for _, k := range slices.Sorted(maps.Keys(given)) {
		x, err := r.setting(k, luaapi.WordSettings, k)
		if err != nil {
			return nil, err
		}
		list, isList := given[k].([]any)
		if !isList {
			list = []any{given[k]}
		}
		if len(list) > MaxValues {
			return nil, r.tooLong(luaapi.WordSettings, k)
		}
		for _, one := range list {
			got, ok := x.Value(one)
			if !ok {
				return nil, i18n.Invalid("err.ext.check.setting_value", r.place(luaapi.WordSettings, k), k, x.Type)
			}
			out[k] = append(out[k], got)
		}
	}
	return out, nil
}
