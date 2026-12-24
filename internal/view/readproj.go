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

// Проекции чтения: fields — какие поля вернуть, comments/log_kinds — сколько записей
// журнала, max_text — до скольки символов резать description и тексты комментариев.
// Общие для MCP и REST; умолчания у них разные (lean).

type ReadOpts struct {
	View     string
	Fields   []string
	Comments *int // nil — не задано
	LogKinds []string
	MaxText  int
	// RoleOf — роль агента по имени (данные пула); имя вне него судится по виду claude-<роль>.
	RoleOf map[string]string

	reports    []string // из view: роли, чей последний комментарий добавить к журналу
	commentMax int      // из view: обрезка комментариев, когда max_text не задан
}

// defaultLogTail — сколько комментариев отдаёт "log" в fields без явного comments.
const defaultLogTail = 5

var (
	fieldCache   = map[reflect.Type][]string{}
	fieldCacheMu sync.Mutex
)

// jsonFields — имена JSON-полей типа (встроенные структуры раскрыты), по алфавиту.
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

// checkFields — нормализует список и отвергает неизвестные поля со списком допустимых.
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

// ReadOptsFromQuery — fields, comments, log_kinds, max_text из query REST.
func ReadOptsFromQuery(q url.Values) (ReadOpts, error) {
	var o ReadOpts
	if q.Get("view") != "" { // наборы по ролям — только MCP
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

// withView подмешивает умолчания представления: явные fields/comments/max_text их заменяют.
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

// cutText режет по символам; второй результат — резали ли.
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

// keepFields оставляет перечисленное; ключ (у задачи без проекта — id) и служебные
// пометки обрезки остаются всегда.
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

// ReadDetail собирает ответ по карточке. lean — экономные умолчания MCP (без журнала).
// Без lean и без параметров возвращается сама карточка: ответ прежний байт-в-байт.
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
	n := -1 // все записи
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
	kinds := map[string]bool{} // пусто — любые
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
			fields = append(fields, "log") // журнал просили явно
		}
		keepFields(m, fields)
	}
	if _, ok := m["description"]; truncated && ok {
		m["truncated"] = true
	}
	return m, nil
}

// ReadTasks применяет fields (и max_text к description) к списку задач типа T.
// Без параметров возвращает список как есть.
func ReadTasks[T any](ts []T, o ReadOpts) (any, error) {
	if err := o.validate(); err != nil {
		return nil, err
	}
	if o.View != "" { // представления — только у карточки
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
		if s, ok := m["description"].(string); ok {
			if c, cut := cutText(s, o.MaxText); cut {
				m["description"], m["truncated"] = c, true
			}
		}
		if len(fields) > 0 {
			keepFields(m, fields)
			if _, ok := m["description"]; !ok {
				delete(m, "truncated")
			}
		}
		out = append(out, m)
	}
	return out, nil
}
