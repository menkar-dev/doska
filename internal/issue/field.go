package issue

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
)

const (
	TypeText        = "text"
	TypeNumber      = "number"
	TypeDate        = "date"
	TypeUser        = "user"
	TypeSelect      = "select"
	TypeMultiselect = "multiselect"
	TypeLink        = "link"
	TypeChecklist   = "checklist"
)

var FieldTypes = []string{TypeText, TypeNumber, TypeDate, TypeUser, TypeSelect, TypeMultiselect, TypeLink}

const (
	maxFields        = 50
	maxOptions       = 100
	maxFieldName     = 60
	maxOptionName    = 60
	maxTextValue     = 2000
	maxLongTextValue = 10000
	maxLinkValue     = 2000
	// float64 keeps 15 significant digits exactly, so no client that reads JSON rounds a value.
	maxNumberDigits = 15
)

type FieldOption struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Color    string `json:"color,omitempty"`
	Archived bool   `json:"archived,omitempty"`
}

type FieldConfig struct {
	Options   []FieldOption `json:"options,omitempty"`
	Min       string        `json:"min,omitempty"`
	Max       string        `json:"max,omitempty"`
	Multiline bool          `json:"multiline,omitempty"`
	// Limited with no Projects is a field of no project: deleting the last one must not give it to all.
	Limited  bool     `json:"limited,omitempty"`
	Projects []string `json:"projects,omitempty"`
}

type FieldDef struct {
	Key, Name, Type string
	Config          FieldConfig
	Pos             int
	Archived        bool
}

// In: the issues of the project have the field; "" is the scope of any project.
func (d FieldDef) In(project string) bool {
	return !d.Config.Limited || project == "" || slices.Contains(d.Config.Projects, project)
}

// mayMissFields: there may be a field the writer of ctx is not to learn of, whatever projects they see.
func mayMissFields(ctx context.Context) bool {
	w := WriterOf(ctx)
	return w != nil && !w.Admin
}

// VisibleTo: a reader who sees none of the projects of a field is not to learn that there is one.
func (d FieldDef) VisibleTo(ctx context.Context) bool {
	w := WriterOf(ctx)
	// not SeesAll: a field of no project is the administrator's, or deleting a hidden project would reveal it
	return !d.Config.Limited || w == nil || w.Admin || slices.ContainsFunc(d.Config.Projects, w.CanSee)
}

func (d FieldDef) Option(ref string) (FieldOption, bool) {
	for _, o := range d.Config.Options {
		if o.ID == ref {
			return o, true
		}
	}
	for _, o := range d.Config.Options {
		if strings.EqualFold(o.Name, ref) {
			return o, true
		}
	}
	return FieldOption{}, false
}

type ValueReads interface {
	TypeReads
	// every custom field, archived ones included; checklists are not among them
	CustomFields(ctx context.Context) ([]FieldDef, error)
	ScreenRows(ctx context.Context) ([]ScreenRow, error)
	// the accounts with a role in the project, their own or of a group
	FieldPeople(ctx context.Context, project string) ([]FieldPerson, error)
}

// FieldPerson: Author is the signature the board shows in issues, Name the display name; the login is not here on purpose.
type FieldPerson struct {
	Author, Name string
	Disabled     bool
}

// memberNamed finds an enabled member by the signature, else by a display name only one of them has.
func memberNamed(people []FieldPerson, name string) (string, bool) {
	found := ""
	for _, p := range people {
		switch {
		case p.Disabled:
		case strings.EqualFold(p.Author, name):
			return p.Author, true
		}
	}
	for _, p := range people {
		if !p.Disabled && p.Name != "" && strings.EqualFold(p.Name, name) {
			if found != "" {
				return "", false
			}
			found = p.Author
		}
	}
	return found, found != ""
}

var numberRe = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

// CanonNumber gives the one spelling a number is stored and compared in.
func CanonNumber(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if !numberRe.MatchString(s) {
		return "", false
	}
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	whole, frac, _ := strings.Cut(s, ".")
	whole, frac = strings.TrimLeft(whole, "0"), strings.TrimRight(frac, "0")
	digits := strings.TrimLeft(whole+frac, "0")
	if len(digits) > maxNumberDigits || len(whole) > maxNumberDigits || len(frac) > maxNumberDigits {
		return "", false
	}
	if whole == "" {
		whole = "0"
	}
	if frac != "" {
		whole += "." + frac
	}
	if neg && whole != "0" {
		whole = "-" + whole
	}
	return whole, true
}

func numberCmp(a, b string) int {
	x, _ := new(big.Rat).SetString(a)
	y, _ := new(big.Rat).SetString(b)
	return x.Cmp(y)
}

func rawString(raw json.RawMessage) (string, bool) {
	var s string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

func emptyValue(raw json.RawMessage) bool {
	switch strings.TrimSpace(string(raw)) {
	case "null", `""`, "[]":
		return true
	}
	s, ok := rawString(raw)
	return ok && strings.TrimSpace(s) == ""
}

func jsonString(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

// CheckFieldValue is the only validator of a custom value: it returns the stored form, nil to remove the key.
// cur is the stored value, which keeps what it already holds (an archived option, a person who left the project).
func CheckFieldValue(ctx context.Context, r ValueReads, project string, d FieldDef, raw, cur json.RawMessage) (json.RawMessage, error) {
	if emptyValue(raw) {
		return nil, nil
	}
	switch d.Type {
	case TypeNumber:
		s, ok := rawString(raw)
		if !ok {
			s = string(raw)
		}
		n, ok := CanonNumber(s)
		if !ok {
			return nil, i18n.Invalid("err.field.number", d.Key, maxNumberDigits)
		}
		if d.Config.Min != "" && numberCmp(n, d.Config.Min) < 0 {
			return nil, i18n.Invalid("err.field.min", d.Key, d.Config.Min)
		}
		if d.Config.Max != "" && numberCmp(n, d.Config.Max) > 0 {
			return nil, i18n.Invalid("err.field.max", d.Key, d.Config.Max)
		}
		return json.RawMessage(n), nil
	case TypeMultiselect:
		var refs []string
		if err := json.Unmarshal(raw, &refs); err != nil {
			return nil, i18n.Invalid("err.field.list", d.Key, optionList(d))
		}
		var had []string
		_ = json.Unmarshal(cur, &had)
		chosen := map[string]bool{}
		for _, ref := range refs {
			o, ok := d.Option(strings.TrimSpace(ref))
			if !ok {
				return nil, i18n.Invalid("err.field.option", d.Key, ref, optionList(d))
			}
			if o.Archived && !slices.Contains(had, o.ID) {
				return nil, i18n.Invalid("err.field.option_archived", d.Key, o.Name)
			}
			chosen[o.ID] = true
		}
		// in the order of the definition, so the same set is the same value
		ids := []string{}
		for _, o := range d.Config.Options {
			if chosen[o.ID] {
				ids = append(ids, o.ID)
			}
		}
		if len(ids) == 0 {
			return nil, nil
		}
		b, _ := json.Marshal(ids)
		return b, nil
	}
	s, ok := rawString(raw)
	if !ok {
		return nil, i18n.Invalid("err.field.string", d.Key, d.Type)
	}
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return nil, i18n.Invalid("err.field.chars", d.Key)
	}
	s = strings.TrimSpace(s)
	switch d.Type {
	case TypeText:
		limit := maxTextValue
		if d.Config.Multiline {
			limit = maxLongTextValue
			s = strings.ReplaceAll(s, "\r\n", "\n")
		} else if strings.ContainsAny(s, "\r\n") {
			return nil, i18n.Invalid("err.field.one_line", d.Key)
		}
		if utf8.RuneCountInString(s) > limit {
			return nil, i18n.Invalid("err.field.long", d.Key, limit)
		}
	case TypeDate:
		if CheckDate(i18n.Key("err.w.due"), s) != nil {
			return nil, i18n.Invalid("err.field.date", d.Key, s)
		}
	case TypeLink:
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
			len(s) > maxLinkValue || strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
			return nil, i18n.Invalid("err.field.link", d.Key)
		}
	case TypeSelect:
		o, ok := d.Option(s)
		if !ok {
			return nil, i18n.Invalid("err.field.option", d.Key, s, optionList(d))
		}
		if had, _ := rawString(cur); o.Archived && had != o.ID {
			return nil, i18n.Invalid("err.field.option_archived", d.Key, o.Name)
		}
		s = o.ID
	case TypeUser:
		asked := s
		if s = AssigneeValue(ctx, s); s == "" {
			return nil, i18n.Invalid("err.field.user", d.Key, asked)
		}
		if had, ok := rawString(cur); ok && had == s {
			break
		}
		people, err := r.FieldPeople(ctx, project)
		if err != nil {
			return nil, err
		}
		// as it was asked: neither who "owner" is nor whether there is such an account
		if s, ok = memberNamed(people, s); !ok {
			return nil, i18n.Invalid("err.field.user", d.Key, asked)
		}
	default:
		return nil, fmt.Errorf("field %s: unknown type %q", d.Key, d.Type)
	}
	return jsonString(s), nil
}

func optionList(d FieldDef) string {
	var ids []string
	for _, o := range d.Config.Options {
		if !o.Archived {
			ids = append(ids, o.ID)
		}
	}
	return strings.Join(ids, ", ")
}

// shown is the value as the journal writes it.
func shown(d FieldDef, raw json.RawMessage) string {
	if raw == nil {
		return ""
	}
	name := func(id string) string {
		if o, ok := d.Option(id); ok {
			return o.Name
		}
		return id
	}
	switch d.Type {
	case TypeNumber:
		return string(raw)
	case TypeMultiselect:
		var ids []string
		_ = json.Unmarshal(raw, &ids)
		for i := range ids {
			ids[i] = name(ids[i])
		}
		return strings.Join(ids, ", ")
	}
	s, _ := rawString(raw)
	if d.Type == TypeSelect {
		return name(s)
	}
	return s
}

func compactJSON(raw json.RawMessage) string {
	if raw == nil {
		return ""
	}
	var v any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if dec.Decode(&v) != nil {
		return string(raw)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// ValueEdit is a write of custom values: to a new issue, to an old one, or by a move to another project.
type ValueEdit struct {
	Project string // where the issue is after the write
	Type    string // and what it is
	Moved   bool
	Custom  string
	Values  map[string]json.RawMessage
	Reason  Paren
}

// ApplyValues validates values over the stored object and returns the new object with one event per changed field.
// A move clears the user fields whose person is not in the new project.
func ApplyValues(ctx context.Context, r ValueReads, in ValueEdit) (string, []i18n.M, error) {
	custom, err := ParseCustom(in.Custom)
	if err != nil {
		return "", nil, err
	}
	defs, err := r.CustomFields(ctx)
	if err != nil {
		return "", nil, err
	}
	byKey := map[string]FieldDef{}
	var accepted []string
	for _, d := range defs {
		byKey[d.Key] = d
		if !d.Archived && d.In(in.Project) && d.VisibleTo(ctx) {
			accepted = append(accepted, d.Key+" ("+d.Type+")")
		}
	}
	values, reason := in.Values, in.Reason
	if in.Moved {
		if values, err = withStrangers(ctx, r, in, defs, custom); err != nil {
			return "", nil, err
		}
	}
	rows, err := r.ScreenRows(ctx)
	if err != nil {
		return "", nil, err
	}
	var events []i18n.M
	for _, k := range slices.Sorted(maps.Keys(values)) {
		if k == FieldDoR || k == FieldDoD {
			if strings.TrimSpace(string(values[k])) == "null" {
				continue
			}
			return "", nil, i18n.Invalid("err.field.checklist", k)
		}
		d, ok := byKey[k]
		_, asked := in.Values[k]
		if !ok || asked && !d.VisibleTo(ctx) {
			return "", nil, i18n.Invalid("err.field.unknown", k, OptStr(strings.Join(accepted, ", ")))
		}
		if d.Archived {
			if strings.TrimSpace(string(values[k])) == "null" {
				continue
			}
			return "", nil, i18n.Invalid("err.field.archived", k)
		}
		if asked && !d.In(in.Project) {
			return "", nil, i18n.Invalid("err.field.not_in_project", k, in.Project)
		}
		if asked && FieldOff(rows, d, in.Project, in.Type) {
			return "", nil, i18n.Invalid("err.field.off", k)
		}
		cur := custom[k]
		held := cur
		if in.Moved && d.Type == TypeUser {
			held = nil
		}
		next, err := CheckFieldValue(ctx, r, in.Project, d, values[k], held)
		if err != nil {
			return "", nil, err
		}
		if compactJSON(next) == compactJSON(cur) {
			continue
		}
		from, to := shown(d, cur), shown(d, next)
		if long(from) || long(to) {
			// the old text and the key are kept for the diff; the catalogue prints neither
			events = append(events, Ev("ev.cf_text", d.Name, reason, from, k))
		} else {
			events = append(events, Ev("ev.cf", d.Name, OptStr(from), OptStr(to), reason, k))
		}
		if next == nil {
			delete(custom, k)
		} else {
			custom[k] = next
		}
	}
	b, err := json.Marshal(custom)
	return string(b), events, err
}

// withStrangers adds to the values of the write an empty one for every user field whose person is not in the new project.
func withStrangers(ctx context.Context, r ValueReads, in ValueEdit, defs []FieldDef, custom map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	values := maps.Clone(in.Values)
	for _, d := range defs {
		who, ok := rawString(custom[d.Key])
		if _, given := in.Values[d.Key]; given || !ok || d.Type != TypeUser || d.Archived || !d.In(in.Project) {
			continue
		}
		people, err := r.FieldPeople(ctx, in.Project)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(people, func(p FieldPerson) bool { return p.Author == who }) {
			if values == nil {
				values = map[string]json.RawMessage{}
			}
			values[d.Key] = json.RawMessage("null")
		}
	}
	return values, nil
}

func long(s string) bool { return utf8.RuneCountInString(s) > 200 || strings.ContainsRune(s, '\n') }
