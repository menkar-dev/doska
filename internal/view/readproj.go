package view

import (
	"bytes"
	"encoding/json"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
)

// Shared by MCP and REST, which differ in defaults (lean).

type ReadOpts struct {
	View     string
	Fields   []string
	Comments *int // nil is not set
	LogKinds []string
	MaxText  int
	// a name outside the pool is judged by the claude-<role> pattern
	RoleOf map[string]string

	reports    []string // roles whose last comment is added to the log
	commentMax int      // used when max_text is not set
}

// without an explicit comments
const defaultLogTail = 5

var (
	fieldCache   = map[reflect.Type][]string{}
	fieldCacheMu sync.Mutex
)

// embedded structs are expanded, sorted by name
func jsonFields(t reflect.Type) []string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	fieldCacheMu.Lock()
	defer fieldCacheMu.Unlock()
	if v, ok := fieldCache[t]; ok {
		return v
	}
	seen := map[string]bool{}
	var walk func(t reflect.Type)
	walk = func(t reflect.Type) {
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			tag := strings.Split(f.Tag.Get("json"), ",")[0]
			if f.Anonymous && tag == "" && f.Type.Kind() == reflect.Struct {
				walk(f.Type)
				continue
			}
			if tag == "-" || !f.IsExported() {
				continue
			}
			if tag == "" {
				tag = f.Name
			}
			seen[tag] = true
		}
	}
	walk(t)
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	fieldCache[t] = out
	return out
}

func checkFields(fields []string, t reflect.Type) ([]string, error) {
	var out []string
	allowed := jsonFields(t)
	for _, f := range fields {
		for _, p := range strings.Split(f, ",") {
			if p = strings.TrimSpace(p); p == "" {
				continue
			}
			if i := sort.SearchStrings(allowed, p); i == len(allowed) || allowed[i] != p {
				return nil, i18n.Invalid("err.read.unknown_field", p, strings.Join(allowed, ", "))
			}
			out = append(out, p)
		}
	}
	return out, nil
}

func (o ReadOpts) validate() error {
	if o.Comments != nil && *o.Comments < 0 {
		return i18n.Invalid("err.read.bad_param", "comments", strconv.Itoa(*o.Comments))
	}
	if o.MaxText < 0 {
		return i18n.Invalid("err.read.bad_param", "max_text", strconv.Itoa(o.MaxText))
	}
	if _, err := o.viewSpec(); err != nil {
		return err
	}
	for _, k := range o.LogKinds {
		if k != "comment" && k != "event" && k != "all" {
			return i18n.Invalid("err.read.bad_param", "log_kinds", k)
		}
	}
	return nil
}

func ReadOptsFromQuery(q url.Values) (ReadOpts, error) {
	var o ReadOpts
	if q.Get("view") != "" { // role views are MCP only
		return o, i18n.Invalid("err.read.view_mcp_only", q.Get("view"))
	}
	for _, f := range q["fields"] {
		for _, p := range strings.Split(f, ",") {
			if p = strings.TrimSpace(p); p != "" {
				o.Fields = append(o.Fields, p)
			}
		}
	}
	for _, k := range q["log_kinds"] {
		for _, p := range strings.Split(k, ",") {
			if p = strings.TrimSpace(p); p != "" {
				o.LogKinds = append(o.LogKinds, p)
			}
		}
	}
	if v := q.Get("comments"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return o, i18n.Invalid("err.read.bad_param", "comments", v)
		}
		o.Comments = &n
	}
	if v := q.Get("max_text"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return o, i18n.Invalid("err.read.bad_param", "max_text", v)
		}
		o.MaxText = n
	}
	return o, o.validate()
}

func (o ReadOpts) Any() bool {
	return o.View != "" || len(o.Fields) > 0 || o.Comments != nil || len(o.LogKinds) > 0 || o.MaxText > 0
}

func (o ReadOpts) viewSpec() (*readView, error) {
	if o.View == "" {
		return nil, nil
	}
	v, ok := readViews[o.View]
	if !ok {
		return nil, i18n.Invalid("err.read.unknown_view", o.View, strings.Join(readViewNames(), ", "))
	}
	return &v, nil
}

// explicit fields, comments and max_text override them
func (o ReadOpts) withView() (ReadOpts, error) {
	v, err := o.viewSpec()
	if err != nil || v == nil {
		return o, err
	}
	if len(o.Fields) == 0 {
		o.Fields = v.Fields
	}
	if o.Comments == nil {
		n := v.Comments
		o.Comments = &n
		o.reports = v.Reports
	}
	if o.MaxText == 0 {
		o.MaxText = v.MaxText
		o.commentMax = v.CommentMax
	}
	return o, nil
}

func ToMap(v any) (map[string]any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var m map[string]any
	return m, dec.Decode(&m)
}

// counts characters
func cutText(s string, max int) (string, bool) {
	if max <= 0 || len(s) <= max {
		return s, false
	}
	r := []rune(s)
	if len(r) <= max {
		return s, false
	}
	return string(r[:max]), true
}

func cutValues(t any, m map[string]any, max int) bool {
	x, ok := t.(interface{ TextFields() []string })
	values, has := m["fields"].(map[string]any)
	if !ok || !has {
		return false
	}
	shortened := false
	for _, k := range x.TextFields() {
		if s, ok := values[k].(string); ok {
			if c, cut := cutText(s, max); cut {
				values[k], shortened = c, true
			}
		}
	}
	return shortened
}

// the key and truncation marks always stay
func keepFields(m map[string]any, fields []string) {
	keep := map[string]bool{"key": true, "truncated": true, "log_total": true}
	if _, ok := m["key"]; !ok {
		keep["id"] = true
	}
	for _, f := range fields {
		keep[f] = true
	}
	for k := range m {
		if !keep[k] {
			delete(m, k)
		}
	}
}

// lean has no log. Without lean and parameters the reply stays byte for byte as it was.
func ReadDetail(d *service.TaskDetailDTO, o ReadOpts, lean bool) (any, error) {
	if err := o.validate(); err != nil {
		return nil, err
	}
	o, err := o.withView()
	if err != nil {
		return nil, err
	}
	fields, err := checkFields(o.Fields, reflect.TypeOf(d))
	if err != nil {
		return nil, err
	}
	if !lean && !o.Any() {
		return d, nil
	}
	wantLog := len(fields) == 0
	for _, f := range fields {
		wantLog = wantLog || f == "log"
	}
	n := -1 // all entries
	switch {
	case o.Comments != nil:
		n, wantLog = *o.Comments, true
	case lean && len(o.LogKinds) > 0:
		n, wantLog = defaultLogTail, true
	case lean && wantLog && len(fields) > 0:
		n = defaultLogTail
	case lean:
		n = 0
	}
	kinds := map[string]bool{} // empty means any
	if o.Comments != nil || len(o.LogKinds) > 0 || (lean && n != 0) {
		if len(o.LogKinds) == 0 {
			kinds["comment"] = true
		}
		for _, k := range o.LogKinds {
			if k == "all" {
				kinds = map[string]bool{}
				break
			}
			kinds[k] = true
		}
	}

	dd := *d
	var truncated bool
	dd.Description, truncated = cutText(dd.Description, o.MaxText)
	dd.Log = nil
	m, err := ToMap(dd)
	if err != nil {
		return nil, err
	}
	delete(m, "log")
	valuesCut := cutValues(dd, m, o.MaxText)

	if wantLog && (n != 0 || len(o.reports) > 0) {
		idx := SelectEntries(d.Log, EntryFilter{Kinds: kinds, Limit: n})
		if len(o.reports) > 0 {
			have := map[int]bool{}
			for _, i := range idx {
				have[i] = true
			}
			for _, role := range o.reports {
				last := SelectEntries(d.Log, EntryFilter{Kinds: map[string]bool{"comment": true}, Role: role, RoleOf: o.RoleOf, SkipDeleted: true, Limit: 1})
				for _, i := range last {
					if !have[i] {
						idx = append(idx, i)
					}
				}
			}
			sort.Ints(idx)
		}
		cmax := o.MaxText
		if cmax == 0 {
			cmax = o.commentMax
		}
		log := make([]map[string]any, 0, len(idx))
		for _, i := range idx {
			em, err := EntryMap(d.Log[i], cmax)
			if err != nil {
				return nil, err
			}
			log = append(log, em)
		}
		m["log"] = log
		if len(log) < len(d.Log) {
			m["log_total"] = len(d.Log)
		}
	} else if len(d.Log) > 0 {
		m["log_total"] = len(d.Log)
	}
	if len(fields) > 0 {
		if o.Comments != nil {
			fields = append(fields, "log") // the log was asked for explicitly
		}
		keepFields(m, fields)
	}
	_, desc := m["description"]
	_, values := m["fields"]
	if truncated && desc || valuesCut && values {
		m["truncated"] = true
	}
	return m, nil
}

func ReadTasks[T any](ts []T, o ReadOpts) (any, error) {
	if err := o.validate(); err != nil {
		return nil, err
	}
	if o.View != "" { // only for a single card
		return nil, i18n.Invalid("err.read.bad_param", "view", o.View)
	}
	fields, err := checkFields(o.Fields, reflect.TypeOf((*T)(nil)).Elem())
	if err != nil {
		return nil, err
	}
	if len(fields) == 0 && o.MaxText == 0 {
		return ts, nil
	}
	out := make([]map[string]any, 0, len(ts))
	for _, t := range ts {
		m, err := ToMap(t)
		if err != nil {
			return nil, err
		}
		if len(fields) > 0 {
			keepFields(m, fields)
		}
		if s, ok := m["description"].(string); ok {
			if c, cut := cutText(s, o.MaxText); cut {
				m["description"], m["truncated"] = c, true
			}
		}
		if cutValues(t, m, o.MaxText) {
			m["truncated"] = true
		}
		out = append(out, m)
	}
	return out, nil
}
