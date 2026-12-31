package issue

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Rights are not checked here: the service requires an administrator.

type FieldOptionInput struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Color    string `json:"color"`
	Archived bool   `json:"archived"`
}

// nil — keep; an empty min or max removes the bound. Options is the whole list.
type FieldInput struct {
	Key       string
	Type      string
	Name      *string
	Options   *[]FieldOptionInput
	Min, Max  *string
	Multiline *bool
	Pos       *int
	Archived  *bool
	// nil — keep; a nil list is all projects
	Projects *[]string
	Author   string
	// what the editor was opened with, keys as FieldSeen gives them; empty — no check
	Seen map[string]string
}

// FieldSeen is a definition in the form two states of it are compared in.
func FieldSeen(name string, c FieldConfig) map[string]string {
	options, _ := json.Marshal(append([]FieldOption{}, c.Options...))
	projects := "*"
	if c.Limited {
		projects = strings.Join(slices.Sorted(slices.Values(c.Projects)), ",")
	}
	return map[string]string{"name": name, "options": string(options), "min": c.Min, "max": c.Max, "multiline": strconv.FormatBool(c.Multiline), "projects": projects}
}

type FieldTx interface {
	ValueReads
	// with the checklist fields, to keep keys and names unique
	FieldNames(ctx context.Context) (map[string]string, error)
	InsertField(ctx context.Context, d FieldDef) error
	SaveField(ctx context.Context, d FieldDef) error
	// takes the field, its values and its lines of the screens; history lines stay, as hidden as they were.
	// Returns the number of issues that lost a value.
	DeleteField(ctx context.Context, d FieldDef) (int, error)
	// the stored values of the key, one per task that has it
	FieldValues(ctx context.Context, key string) ([]json.RawMessage, error)
	// rebuilds the search text of the tasks that hold the key
	ReindexField(ctx context.Context, key string) error
	ReplaceScreen(ctx context.Context, project, typ string, rows []ScreenRow) error
	// the project goes from the screens and from the fields that name it
	DropScreenProject(ctx context.Context, project string) error
	ProjectKeys(ctx context.Context) ([]string, error)
}

var fieldKeyRe = regexp.MustCompile(`^cf_[a-z0-9]([a-z0-9_]{0,38})$`)

func FieldSubject(key string) string { return "field:" + key }

func ValidFieldKey(key string) bool { return fieldKeyRe.MatchString(key) }

func slug(s string) string {
	var b strings.Builder
	gap := false
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if gap && b.Len() > 0 {
				b.WriteByte('_')
			}
			gap = false
			b.WriteRune(r)
		} else {
			gap = true
		}
		if b.Len() >= 36 {
			break
		}
	}
	return b.String()
}

var cyrillic = strings.NewReplacer("а", "a", "б", "b", "в", "v", "г", "g", "д", "d", "е", "e", "ё", "e", "ж", "zh", "з", "z",
	"и", "i", "й", "y", "к", "k", "л", "l", "м", "m", "н", "n", "о", "o", "п", "p", "р", "r", "с", "s", "т", "t", "у", "u",
	"ф", "f", "х", "kh", "ц", "ts", "ч", "ch", "ш", "sh", "щ", "sch", "ъ", "", "ы", "y", "ь", "", "э", "e", "ю", "yu", "я", "ya")

func latinSlug(name string) string { return slug(cyrillic.Replace(strings.ToLower(name))) }

func checkOptions(d FieldDef, in []FieldOptionInput) ([]FieldOption, error) {
	if len(in) > maxOptions {
		return nil, i18n.Invalid("err.field.options_many", d.Key, maxOptions)
	}
	old := map[string]bool{}
	for _, o := range d.Config.Options {
		old[o.ID] = true
	}
	ids, names := map[string]bool{}, map[string]bool{}
	for _, o := range in {
		if o.ID != "" {
			if !old[o.ID] {
				return nil, i18n.Invalid("err.field.option_id", d.Key, o.ID)
			}
			if ids[o.ID] {
				return nil, i18n.Invalid("err.field.option_twice", d.Key, o.ID)
			}
			ids[o.ID] = true
		}
	}
	out := make([]FieldOption, 0, len(in))
	for _, o := range in {
		name, err := CheckName(i18n.Key("err.w.option_name"), o.Name, maxOptionName)
		if err != nil {
			return nil, err
		}
		low := strings.ToLower(name)
		if names[low] {
			return nil, i18n.Invalid("err.field.option_twice", d.Key, name)
		}
		names[low] = true
		color := ""
		if o.Color != "" {
			if color, err = NormColor(o.Color); err != nil {
				return nil, err
			}
		}
		id := o.ID
		if id == "" {
			id = slug(name)
			if id == "" || ids[id] || old[id] {
				id = newItemID()
			}
			ids[id] = true
		}
		out = append(out, FieldOption{ID: id, Name: name, Color: color, Archived: o.Archived})
	}
	return out, nil
}

// apply lays the input over the definition and checks what does not need the database.
func (in FieldInput) apply(d *FieldDef) error {
	if in.Name != nil {
		name, err := CheckName(i18n.Key("err.w.field_name"), *in.Name, maxFieldName)
		if err != nil {
			return err
		}
		d.Name = name
	}
	if in.Options != nil {
		if d.Type != TypeSelect && d.Type != TypeMultiselect {
			return i18n.Invalid("err.field.config", d.Type, "options")
		}
		opts, err := checkOptions(*d, *in.Options)
		if err != nil {
			return err
		}
		d.Config.Options = opts
	}
	for _, b := range []struct {
		name string
		in   *string
		dst  *string
	}{{"min", in.Min, &d.Config.Min}, {"max", in.Max, &d.Config.Max}} {
		if b.in == nil {
			continue
		}
		if d.Type != TypeNumber {
			return i18n.Invalid("err.field.config", d.Type, b.name)
		}
		if strings.TrimSpace(*b.in) == "" {
			*b.dst = ""
			continue
		}
		n, ok := CanonNumber(*b.in)
		if !ok {
			return i18n.Invalid("err.field.number", b.name, maxNumberDigits)
		}
		*b.dst = n
	}
	if d.Config.Min != "" && d.Config.Max != "" && numberCmp(d.Config.Min, d.Config.Max) > 0 {
		return i18n.Invalid("err.field.min_max")
	}
	if in.Multiline != nil {
		if d.Type != TypeText && *in.Multiline {
			return i18n.Invalid("err.field.config", d.Type, "multiline")
		}
		d.Config.Multiline = *in.Multiline
	}
	if in.Pos != nil {
		if *in.Pos < 0 || *in.Pos > 1_000_000 {
			return i18n.Invalid("err.field.pos")
		}
		d.Pos = *in.Pos
	}
	if in.Archived != nil {
		d.Archived = *in.Archived
	}
	return nil
}

func setProjects(ctx context.Context, ft FieldTx, d *FieldDef, in *[]string) error {
	if in == nil {
		return nil
	}
	// an answer says [] of a field of no project: sent back it must not give the field to all
	if *in != nil && len(*in) == 0 && d.Config.Limited {
		return i18n.Invalid("err.field.projects_empty", d.Key)
	}
	var keys []string
	if len(*in) > 0 {
		all, err := ft.ProjectKeys(ctx)
		if err != nil {
			return err
		}
		for _, p := range *in {
			i := slices.IndexFunc(all, func(k string) bool { return strings.EqualFold(k, strings.TrimSpace(p)) })
			if i < 0 {
				return i18n.Invalid("err.field.project", p)
			}
			keys = append(keys, all[i])
		}
		slices.Sort(keys)
		keys = slices.Compact(keys)
	}
	d.Config.Limited, d.Config.Projects = len(keys) > 0, keys
	return nil
}

// fieldNameTaken is the key of the other field that has the name, "" if none.
func fieldNameTaken(names map[string]string, key, name string) string {
	for k, n := range names {
		if k != key && (strings.EqualFold(n, name) || strings.EqualFold(k, name)) {
			return k
		}
	}
	return ""
}

// takenBy says why a new field cannot have the key or the name of the field there is.
func takenBy(ctx context.Context, ft FieldTx, there, key, name string) error {
	defs, err := ft.CustomFields(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(defs, func(d FieldDef) bool { return d.Key == there })
	archived := i >= 0 && defs[i].Archived
	switch {
	case archived && (there != key || strings.EqualFold(defs[i].Name, name)):
		return i18n.Conflict("err.conflict.field_name_archived", name)
	case archived:
		return i18n.Conflict("err.conflict.field_key_archived", key)
	case there == key:
		return i18n.Conflict("err.conflict.field_exists", key)
	}
	return i18n.Conflict("err.conflict.field_name_exists", name)
}

func countActive(defs []FieldDef) int {
	n := 0
	for _, d := range defs {
		if !d.Archived {
			n++
		}
	}
	return n
}

// reserved tells the words a custom field may not be named after.
func CreateField(ctx context.Context, r AdminRepo, in FieldInput, reserved func(string) bool) (string, error) {
	if !slices.Contains(FieldTypes, in.Type) {
		return "", i18n.Invalid("err.field.type", in.Type, strings.Join(FieldTypes, ", "))
	}
	if in.Name == nil {
		return "", i18n.Invalid("err.field.name_required")
	}
	d := FieldDef{Type: in.Type}
	d.Key = strings.TrimSpace(in.Key)
	if d.Key == "" {
		if s := latinSlug(*in.Name); s != "" {
			d.Key = "cf_" + s
		} else if strings.TrimSpace(*in.Name) != "" {
			d.Key = "cf_" + newItemID()
		}
	}
	// "__" is kept for counters derived from a value
	if !fieldKeyRe.MatchString(d.Key) || strings.Contains(d.Key, "__") {
		return "", i18n.Invalid("err.field.key", d.Key)
	}
	if (d.Type == TypeSelect || d.Type == TypeMultiselect) && in.Options == nil {
		in.Options = &[]FieldOptionInput{}
	}
	if err := in.apply(&d); err != nil {
		return "", err
	}
	if reserved(d.Name) {
		return "", i18n.Invalid("err.field.name_reserved", d.Name)
	}
	err := r.Write(ctx, func(tx AdminTx) error {
		ft := tx.FieldTx()
		names, err := ft.FieldNames(ctx)
		if err != nil {
			return err
		}
		if _, ok := names[d.Key]; ok {
			return takenBy(ctx, ft, d.Key, d.Key, d.Name)
		}
		if k := fieldNameTaken(names, d.Key, d.Name); k != "" {
			return takenBy(ctx, ft, k, d.Key, d.Name)
		}
		// values left in issues under a key nobody defines would come up as values of the new type
		left, err := ft.FieldValues(ctx, d.Key)
		if err != nil {
			return err
		}
		if len(left) > 0 {
			return i18n.Conflict("err.conflict.field_values_left", d.Key, len(left))
		}
		defs, err := ft.CustomFields(ctx)
		if err != nil {
			return err
		}
		if countActive(defs) >= maxFields {
			return i18n.Invalid("err.field.too_many", maxFields)
		}
		if err := setProjects(ctx, ft, &d, in.Projects); err != nil {
			return err
		}
		if in.Pos == nil {
			d.Pos = len(defs) + 1
		}
		if err := ft.InsertField(ctx, d); err != nil {
			return err
		}
		return tx.Audit(ctx, in.Author, FieldSubject(d.Key), Ev("au.field_created", d.Name, d.Type))
	})
	return d.Key, err
}

func customField(ctx context.Context, ft FieldTx, key string) (FieldDef, error) {
	defs, err := ft.CustomFields(ctx)
	if err != nil {
		return FieldDef{}, err
	}
	for _, d := range defs {
		if d.Key == key {
			return d, nil
		}
	}
	return FieldDef{}, i18n.NotFound("err.nf.field", key)
}

// An option that tasks hold cannot be dropped from the list, only archived.
func optionsInUse(ctx context.Context, ft FieldTx, old, next FieldDef) error {
	kept := map[string]bool{}
	for _, o := range next.Config.Options {
		kept[o.ID] = true
	}
	var gone []FieldOption
	for _, o := range old.Config.Options {
		if !kept[o.ID] {
			gone = append(gone, o)
		}
	}
	if len(gone) == 0 {
		return nil
	}
	values, err := ft.FieldValues(ctx, old.Key)
	if err != nil {
		return err
	}
	for _, o := range gone {
		n := 0
		for _, v := range values {
			ids := []string{}
			if s, ok := rawString(v); ok {
				ids = []string{s}
			} else {
				_ = json.Unmarshal(v, &ids)
			}
			if slices.Contains(ids, o.ID) {
				n++
			}
		}
		if n > 0 {
			return i18n.Invalid("err.field.option_used", o.Name, n)
		}
	}
	return nil
}

func UpdateField(ctx context.Context, r AdminRepo, key string, in FieldInput, reserved func(string) bool) error {
	return r.Write(ctx, func(tx AdminTx) error {
		ft := tx.FieldTx()
		old, err := customField(ctx, ft, key)
		if err != nil {
			return err
		}
		if in.Type != "" && in.Type != old.Type {
			return i18n.Invalid("err.field.type_fixed", key, old.Type)
		}
		if in.Key != "" && in.Key != key {
			return i18n.Invalid("err.field.key_fixed", key)
		}
		if err := CheckSeen(in.Seen, FieldSeen(old.Name, old.Config)); err != nil {
			return err
		}
		d := old
		d.Config.Options = slices.Clone(old.Config.Options)
		if err := in.apply(&d); err != nil {
			return err
		}
		if d.Name != old.Name {
			if reserved(d.Name) {
				return i18n.Invalid("err.field.name_reserved", d.Name)
			}
			names, err := ft.FieldNames(ctx)
			if err != nil {
				return err
			}
			if k := fieldNameTaken(names, key, d.Name); k != "" {
				return takenBy(ctx, ft, k, key, d.Name)
			}
		}
		if old.Archived && !d.Archived {
			defs, err := ft.CustomFields(ctx)
			if err != nil {
				return err
			}
			if countActive(defs) >= maxFields {
				return i18n.Invalid("err.field.too_many", maxFields)
			}
		}
		if err := setProjects(ctx, ft, &d, in.Projects); err != nil {
			return err
		}
		if err := optionsInUse(ctx, ft, old, d); err != nil {
			return err
		}
		before, _ := json.Marshal(old)
		after, _ := json.Marshal(d)
		if string(before) == string(after) {
			return nil
		}
		if err := ft.SaveField(ctx, d); err != nil {
			return err
		}
		if old.Config.Limited != d.Config.Limited || !slices.Equal(old.Config.Projects, d.Config.Projects) {
			if d.Type == TypeText && d.Archived == old.Archived {
				if err := ft.ReindexField(ctx, key); err != nil {
					return err
				}
			}
			moved := Ev("au.field_projects_all", d.Name)
			if d.Config.Limited {
				moved = Ev("au.field_projects", d.Name, OptStr(strings.Join(d.Config.Projects, ", ")))
			}
			if err := tx.Audit(ctx, in.Author, FieldSubject(key), moved); err != nil {
				return err
			}
			// nothing else to tell of
			same := old
			same.Config.Limited, same.Config.Projects = d.Config.Limited, d.Config.Projects
			if b, _ := json.Marshal(same); string(b) == string(after) {
				return nil
			}
		}
		ev := Ev("au.field_changed", d.Name)
		if d.Archived != old.Archived {
			if d.Type == TypeText {
				if err := ft.ReindexField(ctx, key); err != nil {
					return err
				}
			}
			ev = Ev("au.field_restored", d.Name)
			if d.Archived {
				ev = Ev("au.field_archived", d.Name)
			}
		}
		return tx.Audit(ctx, in.Author, FieldSubject(key), ev)
	})
}

// FieldTold is what the window of the deletion told about the field.
type FieldTold struct {
	Type   string
	Issues int
}

// DeleteField removes an archived field for good and returns how many issues lost a value. The issues are not
// marked as changed: nobody was shown the value of an archived field.
// With seen, a field that is not the one its author was asked about stays.
func DeleteField(ctx context.Context, r AdminRepo, key, author string, seen *FieldTold) (int, error) {
	n := 0
	err := r.Write(ctx, func(tx AdminTx) error {
		ft := tx.FieldTx()
		d, err := customField(ctx, ft, key)
		if err != nil {
			return err
		}
		if !d.Archived {
			return i18n.Conflict("err.conflict.field_in_use", d.Name)
		}
		if n, err = ft.DeleteField(ctx, d); err != nil {
			return err
		}
		if seen != nil && (seen.Type != d.Type || seen.Issues != n) {
			return i18n.Conflict("err.conflict.field_stale", d.Name)
		}
		return tx.Audit(ctx, author, FieldSubject(key), Ev("au.field_deleted", d.Name, key, n))
	})
	return n, err
}

// OrderFields puts the named active fields first, in that order; the others keep theirs after them.
func OrderFields(ctx context.Context, r AdminRepo, keys []string, author string) error {
	return r.Write(ctx, func(tx AdminTx) error {
		ft := tx.FieldTx()
		defs, err := ft.CustomFields(ctx)
		if err != nil {
			return err
		}
		active := map[string]FieldDef{}
		for _, d := range defs {
			if !d.Archived {
				active[d.Key] = d
			}
		}
		next := make([]FieldDef, 0, len(active))
		for _, k := range keys {
			d, ok := active[k]
			if !ok {
				return i18n.NotFound("err.nf.field", k)
			}
			delete(active, k)
			next = append(next, d)
		}
		for _, d := range defs {
			if _, ok := active[d.Key]; ok {
				next = append(next, d)
			}
		}
		changed := false
		names := make([]string, len(next))
		for i, d := range next {
			names[i] = d.Name
			if d.Pos == i+1 {
				continue
			}
			d.Pos, changed = i+1, true
			if err := ft.SaveField(ctx, d); err != nil {
				return err
			}
		}
		if !changed {
			return nil
		}
		return tx.Audit(ctx, author, "field", Ev("au.fields_ordered", strings.Join(names, ", ")))
	})
}
