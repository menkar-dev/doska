package issue

import (
	"context"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Rules go by the level of a type, never by its key.
const (
	LevelSub      = 0
	LevelStandard = 1
	LevelTop      = 2
)

// TaskType is a row of the dictionary of issue types; Icon is the inside of a 14×14 SVG drawn over the colour.
type TaskType struct {
	Key     string   `json:"key"`
	Label   string   `json:"label"`
	Level   int      `json:"level"`
	Color   string   `json:"-"`
	Icon    string   `json:"-"`
	Aliases []string `json:"-"`
	// an archived type stays on the issues that have it and is offered to no other
	Archived bool `json:"archived,omitempty"`
}

// Name is the label in the language: a type that still has its standard name is translated by the catalog.
func (t TaskType) Name(lang string) string {
	k := "type." + t.Key
	if en := i18n.Tr(i18n.DefaultLng, k); en != k && en == t.Label {
		return i18n.Tr(lang, k)
	}
	return t.Label
}

// Text lets a type stand as an argument of a message.
func (t TaskType) Text(lang string) string { return t.Name(lang) }

// Types is the dictionary in its order.
type Types []TaskType

// Find gives a placeholder of the standard level for a key the dictionary does not have.
func (ts Types) Find(key string) (TaskType, bool) {
	for _, t := range ts {
		if t.Key == key {
			return t, true
		}
	}
	return TaskType{Key: key, Label: key, Level: LevelStandard}, false
}

func (ts Types) Name(lang, key string) string {
	t, _ := ts.Find(key)
	return t.Name(lang)
}

func (ts Types) Level(key string) int {
	t, _ := ts.Find(key)
	return t.Level
}

func (ts Types) Keys() []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.Key
	}
	return out
}

// At are the types of the level.
func (ts Types) At(level int) Types {
	out := Types{}
	for _, t := range ts {
		if t.Level == level {
			out = append(out, t)
		}
	}
	return out
}

func (ts Types) OfLevel(level int) []string { return ts.At(level).Keys() }

// «Task, Bug or Story»
func (ts Types) either() any {
	switch len(ts) {
	case 0:
		return ""
	case 1:
		return ts[0]
	}
	return i18n.M{Key: i18n.Key("err.type.or").Key, Args: []any{typeNames(ts[:len(ts)-1]), ts[len(ts)-1]}}
}

type typeNames Types

func (ts typeNames) Text(lang string) string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.Name(lang)
	}
	return strings.Join(out, ", ")
}

// lastStandard: no other type of the standard level is left to offer.
func (ts Types) lastStandard(key string) bool {
	return !slices.ContainsFunc(ts, func(t TaskType) bool { return t.Key != key && t.Level == LevelStandard && !t.Archived })
}

// StandardKey is the key when v is exactly one of a new board: a filter needs no dictionary for it, the key of a type
// never changes.
func StandardKey(v string) (string, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	_, ok := StandardTypes.Find(v)
	return v, ok
}

// Norm takes a key, an alias or a name. Empty stays empty: the caller decides.
func (ts Types) Norm(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" {
		return "", nil
	}
	for _, t := range ts {
		if t.Key == v || slices.Contains(t.Aliases, v) {
			return t.Key, nil
		}
	}
	for _, t := range ts {
		if strings.ToLower(t.Label) == v {
			return t.Key, nil
		}
	}
	return "", i18n.Invalid("err.type.unknown", v, ts.choice())
}

// «task, bug or story»
func (ts Types) choice() any {
	keys := ts.Keys()
	if len(keys) < 2 {
		return strings.Join(keys, "")
	}
	return i18n.M{Key: i18n.Key("err.type.or").Key, Args: []any{strings.Join(keys[:len(keys)-1], ", "), keys[len(keys)-1]}}
}

// ProjectTypes is the set of a project. Empty only for an issue without a project, which takes any type.
type ProjectTypes struct {
	Types   []string `json:"types"`
	Default string   `json:"default,omitempty"`
}

func (p ProjectTypes) Allows(key string) bool {
	return len(p.Types) == 0 || slices.Contains(p.Types, key)
}

// NewProjectTypes is what a project starts with: the built-in types still on offer, task by default.
func NewProjectTypes(ts Types) ProjectTypes {
	offered := ProjectTypes{}.Filter(ts)
	var out ProjectTypes
	for _, t := range offered {
		if _, ok := StandardTypes.Find(t.Key); ok {
			out.Types = append(out.Types, t.Key)
		}
	}
	// task is gone or archived: the first standard type stands in
	for _, key := range append([]string{StandardTypes[0].Key}, offered.OfLevel(LevelStandard)...) {
		if t, ok := offered.Find(key); ok {
			if !slices.Contains(out.Types, t.Key) {
				out.Types = append(out.Types, t.Key)
			}
			out.Default = t.Key
			break
		}
	}
	return out
}

// Offers is whether an issue of the project may take the type.
func (p ProjectTypes) Offers(t TaskType) bool { return !t.Archived && p.Allows(t.Key) }

// Filter keeps the types on offer.
func (p ProjectTypes) Filter(ts Types) Types {
	out := Types{}
	for _, t := range ts {
		if p.Offers(t) {
			out = append(out, t)
		}
	}
	return out
}

// TypeReads is what a decision about a type needs.
type TypeReads interface {
	Types(ctx context.Context) (Types, error)
	ProjectTypes(ctx context.Context, project string) (ProjectTypes, error)
}

// CheckProjectType refuses a type outside the set of the project.
func CheckProjectType(ts Types, set ProjectTypes, project, typ string) error {
	t, _ := ts.Find(typ)
	if t.Archived {
		return i18n.Invalid("err.type.archived", t)
	}
	if set.Allows(typ) {
		return nil
	}
	return i18n.Invalid("err.type.not_in_project", project, t, strings.Join(set.Filter(ts).Keys(), ", "))
}

// ChildType is the type of a new issue nobody named: under nothing and under the top level — the default of the
// project or its first standard type, under anything else — a subtask. parentLevel is -1 without a parent.
func ChildType(ts Types, set ProjectTypes, parentLevel int) string {
	want := LevelStandard
	if parentLevel >= 0 && parentLevel < LevelTop {
		want = LevelSub
	}
	allowed := set.Filter(ts)
	def, has := allowed.Find(set.Default)
	if has && (parentLevel < 0 || def.Level == want) {
		return def.Key
	}
	for _, level := range []int{want, LevelStandard} {
		if keys := allowed.OfLevel(level); len(keys) > 0 {
			return keys[0]
		}
	}
	if len(allowed) > 0 {
		return allowed[0].Key
	}
	return ""
}

// StandardTypes is the dictionary as a new board has it, for code that works without a database.
var StandardTypes = func() Types {
	std := func(key string, level int, color, icon string, aliases ...string) TaskType {
		return TaskType{Key: key, Label: i18n.Tr(i18n.DefaultLng, "type."+key), Level: level, Color: color, Icon: icon, Aliases: aliases}
	}
	return Types{
		std("task", LevelStandard, "#3d7be6", `<path d="M4 5h6M4 7.5h6M4 10h3.5" fill="none" stroke="#fff" stroke-width="1.5" stroke-linecap="round"/>`, "задача", "issue"),
		std("bug", LevelStandard, "#d9443a", `<circle cx="7" cy="7" r="3.2" fill="#fff"/>`, "баг", "ошибка", "defect"),
		std("story", LevelStandard, "#2f9e6a", `<path d="M4.5 3.5h5v7.5L7 9.2l-2.5 1.8z" fill="#fff"/>`, "история", "user story", "userstory"),
		std("epic", LevelTop, "#8146d8", `<path d="M8 2.5 4 8h3l-1 3.5L10 6H7z" fill="#fff"/>`, "эпик"),
		std("subtask", LevelSub, "#3b93cf", `<rect x="3" y="3" width="5" height="5" rx="1" fill="none" stroke="#fff" stroke-width="1.3"/><rect x="6" y="6" width="5" height="5" rx="1" fill="#fff"/>`, "подзадача", "sub-task", "sub_task"),
	}
}()
