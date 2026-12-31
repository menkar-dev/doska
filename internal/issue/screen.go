package issue

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// ScreenRow is a stored line of the field configuration; an empty project or type means any.
type ScreenRow struct {
	Project, Type, Field       string
	OnCreate, OnView, Required bool
	Pos                        int      // 0 — the default place
	Simple                     []string // projects in the simple mode: no line is about them
}

// ScreenField is what holds for one field of the issues of one project and type.
type ScreenField struct {
	Key, Name, Type string // Name and Type only of custom fields
	OnCreate        bool
	OnView          bool
	Required        bool
	Pos             int
	// what a configuration may change
	Locked, Creatable, Requirable bool
	// where the values come from: "project+type", "project", "type", "default", "builtin"
	Source string
}

type Screen []ScreenField

// systemScreen is the built-in screen, in the order of the issue page.
var systemScreen = []struct {
	key                           string
	locked, creatable, requirable bool
}{
	{"title", true, true, false},
	{"description", false, true, true},
	{"project", true, true, false},
	{"type", true, true, false},
	{"status", true, true, false},
	{"priority", false, true, false},
	{"assignee", false, true, true},
	{"reporter", false, true, false},
	{"sprint", false, true, false},
	{"fix_version", false, false, false},
	{"parent", false, true, true},
	{"estimate", false, true, true},
	{"estimate_hours", false, false, false},
	{"remaining_hours", false, false, false},
	{"spent", false, false, false},
	{"start_date", false, false, false},
	{"due", false, true, true},
	{"value", false, true, true},
	{"tags", false, true, true},
	{"refs", false, false, false},
	{"watchers", false, false, false},
}

// the custom fields stand between the system ones and the watchers
const (
	screenStep    = 10
	screenCustom  = 1000
	screenTail    = 9000
	screenTailKey = "watchers"
)

func builtinScreen(custom []FieldDef, project string) Screen {
	var out Screen
	for i, f := range systemScreen {
		pos := (i + 1) * screenStep
		if f.key == screenTailKey {
			pos = screenTail
		}
		out = append(out, ScreenField{Key: f.key, OnCreate: f.creatable, OnView: true, Required: f.locked, Pos: pos,
			Locked: f.locked, Creatable: f.creatable, Requirable: f.requirable, Source: "builtin"})
	}
	n := 0
	for _, d := range custom {
		if d.Archived {
			continue
		}
		// counted whether it is here or not: a field keeps its default place in every project
		n++
		if d.In(project) {
			out = append(out, ScreenField{Key: d.Key, Name: d.Name, Type: d.Type, OnView: true, Pos: screenCustom + n*screenStep,
				Creatable: true, Requirable: true, Source: "builtin"})
		}
	}
	return out
}

// specificity of a row for a project and type: 0 — not about them
func (r ScreenRow) specificity(project, typ string) (int, string) {
	if r.Project != "" && r.Project != project || r.Type != "" && r.Type != typ || slices.Contains(r.Simple, project) {
		return 0, ""
	}
	switch {
	case r.Project != "" && r.Type != "":
		return 4, "project+type"
	case r.Project != "":
		return 3, "project"
	case r.Type != "":
		return 2, "type"
	}
	return 1, "default"
}

func winningRow(rows []ScreenRow, project, typ, field string) (best ScreenRow, source string) {
	top := 0
	for _, r := range rows {
		if r.Field != field {
			continue
		}
		if n, s := r.specificity(project, typ); n > top {
			top, best, source = n, r, s
		}
	}
	return best, source
}

// ResolveScreen lays the stored rows over the built-in screen: the most specific row of a field wins.
func ResolveScreen(rows []ScreenRow, custom []FieldDef, project, typ string) Screen {
	out := builtinScreen(custom, project)
	for i := range out {
		f := &out[i]
		r, source := winningRow(rows, project, typ, f.Key)
		if source == "" {
			continue
		}
		f.Source = source
		if r.Pos > 0 {
			f.Pos = r.Pos
		}
		if !f.Locked {
			f.OnView, f.OnCreate, f.Required = r.OnView, r.OnCreate && f.Creatable, r.Required && f.Requirable
		}
	}
	slices.SortStableFunc(out, func(a, b ScreenField) int { return cmp.Compare(a.Pos, b.Pos) })
	return out
}

// FieldOff: the field is neither shown nor asked here, so its value is not taken and not given out.
func FieldOff(rows []ScreenRow, d FieldDef, project, typ string) bool {
	if !d.In(project) {
		return true
	}
	r, source := winningRow(rows, project, typ, d.Key)
	return source != "" && !r.OnView && !r.OnCreate
}

// Shown is the order the fields of an issue are shown in.
func (s Screen) Shown() []string {
	out := []string{}
	for _, f := range s {
		if f.OnView {
			out = append(out, f.Key)
		}
	}
	return out
}

func (f ScreenField) label() any {
	if f.Name != "" {
		return f.Name + " (" + f.Key + ")"
	}
	return f.Key
}

// requiredScreen is nil while no line requires a field.
func requiredScreen(ctx context.Context, r ValueReads, project, typ string) (Screen, error) {
	rows, err := r.ScreenRows(ctx)
	if err != nil || !slices.ContainsFunc(rows, func(x ScreenRow) bool { return x.Required }) {
		return nil, err
	}
	custom, err := r.CustomFields(ctx)
	if err != nil {
		return nil, err
	}
	types, err := r.Types(ctx)
	if err != nil {
		return nil, err
	}
	top := types.Level(typ) == LevelTop
	var out Screen
	for _, f := range ResolveScreen(rows, custom, project, typ) {
		// the top level has no parent to ask for
		if f.Required && !f.Locked && !(f.Key == "parent" && top) {
			out = append(out, f)
		}
	}
	return out, nil
}

func requiredError(f ScreenField) error { return i18n.Invalid("err.field.required", f.label()) }

func hasCustom(custom, key string) bool {
	values, err := ParseCustom(custom)
	return err == nil && values[key] != nil
}

func filledNew(n NewTask, custom, key string) bool {
	switch key {
	case "description":
		return strings.TrimSpace(n.Description) != ""
	case "assignee":
		return n.Assignee != ""
	case "parent":
		return n.Parent != 0
	case "estimate":
		return n.Points != nil
	case "due":
		return n.Due != ""
	case "value":
		return n.Value != nil
	case "tags":
		return len(NormTags(n.Tags)) > 0
	}
	return hasCustom(custom, key)
}

// emptied: the edit takes away what a required field held.
func (u *upd) emptied(key string) bool {
	d := u.d
	cur, next := d.cur, d.next
	switch key {
	case "description":
		return strings.TrimSpace(cur.Description) != "" && strings.TrimSpace(next.Description) == ""
	case "assignee":
		return cur.Assignee != "" && next.Assignee == ""
	case "parent":
		return d.parent.changed && d.parent.new == 0
	case "estimate":
		return cur.Points != nil && next.Points == nil
	case "due":
		return cur.Due != "" && next.Due == ""
	case "value":
		return cur.Value != nil && next.Value == nil
	case "tags":
		return d.tagsChanged && len(d.tags) == 0
	}
	return hasCustom(cur.Custom, key) && !hasCustom(next.Custom, key)
}

func (u *upd) required(ctx context.Context) error {
	screen, err := requiredScreen(ctx, u.tx, u.d.next.Project, u.d.next.Type)
	if err != nil {
		return err
	}
	for _, f := range screen {
		if u.emptied(f.Key) {
			return requiredError(f)
		}
	}
	return nil
}
