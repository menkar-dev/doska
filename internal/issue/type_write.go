package issue

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Rights are not checked here: the service requires an administrator.

// TypeInput: nil — keep.
type TypeInput struct {
	Key      string    `json:"key"`
	Name     *string   `json:"name"`
	Icon     *string   `json:"icon"`
	Color    *string   `json:"color"`
	Level    *int      `json:"level"`
	Pos      *int      `json:"pos"`
	Aliases  *[]string `json:"aliases"`
	Archived *bool     `json:"archived"`
	Author   string    `json:"author"`
}

type TypeTx interface {
	TypeReads
	InsertType(ctx context.Context, t TaskType, pos int) error
	// pos < 0 — keep the place
	SaveType(ctx context.Context, t TaskType, pos int) error
	DeleteType(ctx context.Context, key string) error
	// how many issues have the type and how many projects name it in their set
	TypeUse(ctx context.Context, key string) (issues, projects int, err error)
	// how many projects in use have the type as their default: the set of an archived one cannot be changed
	DefaultOf(ctx context.Context, key string) (int, error)
	SetProjectTypes(ctx context.Context, project string, set ProjectTypes) error
}

const (
	maxTypeName = 40
	maxAliases  = 10
)

var typeKeyRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

func TypeSubject(key string) string { return "type:" + key }

func (in TypeInput) apply(t *TaskType) error {
	if in.Name != nil {
		name, err := CheckName(i18n.Key("err.w.type_name"), *in.Name, maxTypeName)
		if err != nil {
			return err
		}
		t.Label = standardName(t.Key, name)
	}
	if in.Color != nil {
		color, err := NormColor(*in.Color)
		if err != nil {
			return err
		}
		t.Color = color
	}
	if in.Icon != nil {
		body, err := iconOf(strings.TrimSpace(*in.Icon), t.Icon)
		if err != nil {
			return err
		}
		t.Icon = body
	}
	if in.Level != nil {
		if *in.Level < LevelSub || *in.Level > LevelTop {
			return i18n.Invalid("err.type.level")
		}
		t.Level = *in.Level
	}
	if in.Pos != nil && (*in.Pos < 0 || *in.Pos > 1_000_000) {
		return i18n.Invalid("err.field.pos")
	}
	if in.Archived != nil {
		t.Archived = *in.Archived
	}
	if in.Aliases != nil {
		t.Aliases = []string{}
		for _, a := range *in.Aliases {
			a = strings.ToLower(strings.TrimSpace(a))
			if a == "" || slices.Contains(t.Aliases, a) {
				continue
			}
			if len([]rune(a)) > maxTypeName || len(t.Aliases) == maxAliases {
				return i18n.Invalid("err.type.aliases", maxAliases, maxTypeName)
			}
			t.Aliases = append(t.Aliases, a)
		}
	}
	return nil
}

// standardName turns the name of a built-in type in any language into the stored one, which the catalog translates.
func standardName(key, name string) string {
	std, ok := StandardTypes.Find(key)
	if !ok {
		return name
	}
	for _, lang := range i18n.Langs {
		if strings.EqualFold(name, std.Name(lang)) {
			return std.Label
		}
	}
	return name
}

// keepOldName makes the name a type had an alias of it, so that searches by it go on working. The words of a type are
// its own, so no other type has it.
func keepOldName(t *TaskType, old string) {
	old = strings.ToLower(old)
	if old == strings.ToLower(t.Label) || old == t.Key || slices.Contains(t.Aliases, old) || len(t.Aliases) >= maxAliases {
		return
	}
	t.Aliases = append(t.Aliases, old)
}

// no word may name two types
func typeWordsFree(all Types, t TaskType) error {
	mine := append([]string{t.Key, strings.ToLower(t.Label)}, t.Aliases...)
	for _, o := range all {
		if o.Key == t.Key {
			continue
		}
		for _, w := range append([]string{o.Key, strings.ToLower(o.Label)}, o.Aliases...) {
			if slices.Contains(mine, w) {
				return i18n.Conflict("err.conflict.type_word", w, o)
			}
		}
	}
	return nil
}

func CreateType(ctx context.Context, r AdminRepo, in TypeInput) (string, error) {
	t := TaskType{Key: strings.ToLower(strings.TrimSpace(in.Key)), Level: LevelStandard, Aliases: []string{}}
	if in.Name == nil {
		return "", i18n.Invalid("err.type.name_required")
	}
	derived := t.Key == ""
	if derived {
		t.Key = typeKeyOf(*in.Name)
	}
	if !typeKeyRe.MatchString(t.Key) {
		return "", i18n.Invalid("err.type.key", t.Key)
	}
	if err := in.apply(&t); err != nil {
		return "", err
	}
	err := r.Write(ctx, func(atx AdminTx) error {
		tx := atx.TypeTx()
		all, err := tx.Types(ctx)
		if err != nil {
			return err
		}
		if derived {
			t.Key = freeTypeKey(all, t)
		}
		if _, ok := all.Find(t.Key); ok {
			return i18n.Conflict("err.conflict.type_exists", t.Key)
		}
		if err := typeWordsFree(all, t); err != nil {
			return err
		}
		pos := -1
		if in.Pos != nil {
			pos = *in.Pos
		}
		if err := tx.InsertType(ctx, t, pos); err != nil {
			return err
		}
		return atx.Audit(ctx, in.Author, TypeSubject(t.Key), Ev("au.type_created", t.Key, t.Level))
	})
	return t.Key, err
}

func UpdateType(ctx context.Context, r AdminRepo, key string, in TypeInput) error {
	return r.Write(ctx, func(atx AdminTx) error {
		tx := atx.TypeTx()
		all, err := tx.Types(ctx)
		if err != nil {
			return err
		}
		t, ok := all.Find(key)
		if !ok {
			return i18n.NotFound("err.type.not_found", key)
		}
		level, archived, label := t.Level, t.Archived, t.Label
		if err := in.apply(&t); err != nil {
			return err
		}
		keepOldName(&t, label)
		if err := typeWordsFree(all, t); err != nil {
			return err
		}
		if t.Level != level {
			// the hierarchy of the issues that have it was checked for the old level
			issues, _, err := tx.TypeUse(ctx, key)
			if err != nil {
				return err
			}
			if issues > 0 {
				return i18n.Conflict("err.conflict.type_used", t, issues)
			}
		}
		if level == LevelStandard && (t.Level != level || t.Archived && !archived) && all.lastStandard(key) {
			return i18n.Conflict("err.conflict.type_last_standard", t)
		}
		if t.Archived && !archived {
			projects, err := tx.DefaultOf(ctx, key)
			if err != nil {
				return err
			}
			if projects > 0 {
				return i18n.Conflict("err.conflict.type_is_default", t, projects)
			}
		}
		pos := -1
		if in.Pos != nil {
			pos = *in.Pos
		}
		if err := tx.SaveType(ctx, t, pos); err != nil {
			return err
		}
		e := Ev("au.type_changed", key)
		switch {
		case t.Level != level:
			e = Ev("au.type_level", key, level, t.Level)
		case t.Archived && !archived:
			e = Ev("au.type_archived", key)
		case archived && !t.Archived:
			e = Ev("au.type_restored", key)
		}
		return atx.Audit(ctx, in.Author, TypeSubject(key), e)
	})
}

// DeleteType removes a type nothing uses.
func DeleteType(ctx context.Context, r AdminRepo, key, author string) error {
	return r.Write(ctx, func(atx AdminTx) error {
		tx := atx.TypeTx()
		all, err := tx.Types(ctx)
		if err != nil {
			return err
		}
		t, ok := all.Find(key)
		if !ok {
			return i18n.NotFound("err.type.not_found", key)
		}
		issues, projects, err := tx.TypeUse(ctx, key)
		if err != nil {
			return err
		}
		if issues > 0 {
			return i18n.Conflict("err.conflict.type_used", t, issues)
		}
		if projects > 0 {
			return i18n.Conflict("err.conflict.type_in_set", t, projects)
		}
		if t.Level == LevelStandard && all.lastStandard(key) {
			return i18n.Conflict("err.conflict.type_last_standard", t)
		}
		if err := tx.DeleteType(ctx, key); err != nil {
			return err
		}
		return atx.Audit(ctx, author, TypeSubject(key), Ev("au.type_deleted", key))
	})
}

// SetProjectTypes replaces the set of a project. One type at least stays in it, with one default.
func SetProjectTypes(ctx context.Context, r AdminRepo, project string, set ProjectTypes, author string) error {
	return r.Write(ctx, func(atx AdminTx) error {
		ptx := atx.ProjectTx()
		if err := requireProject(ctx, ptx, project); err != nil {
			return err
		}
		if err := CheckProjectWritable(ctx, ptx, project); err != nil {
			return err
		}
		tx := atx.TypeTx()
		all, err := tx.Types(ctx)
		if err != nil {
			return err
		}
		var keys []string
		for _, v := range set.Types {
			key, err := all.Norm(v)
			if err != nil {
				return err
			}
			if key != "" && !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
		set.Types = keys
		if len(keys) == 0 {
			return i18n.Invalid("err.type.set_empty")
		}
		if len(set.Filter(all)) == 0 {
			t, _ := all.Find(keys[0])
			return i18n.Invalid("err.type.archived", t)
		}
		if set.Default != "" {
			if set.Default, err = all.Norm(set.Default); err != nil {
				return err
			}
			if !slices.Contains(keys, set.Default) {
				return i18n.Invalid("err.type.default_outside", set.Default)
			}
		} else {
			was, err := tx.ProjectTypes(ctx, project)
			if err != nil {
				return err
			}
			if !slices.Contains(keys, was.Default) {
				t, _ := all.Find(was.Default)
				return i18n.Invalid("err.type.default_required", t)
			}
			set.Default = was.Default
		}
		if t, _ := all.Find(set.Default); t.Archived {
			return i18n.Invalid("err.type.archived", t)
		}
		if err := tx.SetProjectTypes(ctx, project, set); err != nil {
			return err
		}
		return atx.Audit(ctx, author, ProjectSubject(project), Ev("au.project_types", strings.Join(keys, ", ")))
	})
}

var cyrillic = strings.NewReplacer("а", "a", "б", "b", "в", "v", "г", "g", "д", "d", "е", "e", "ё", "e", "ж", "zh", "з", "z",
	"и", "i", "й", "y", "к", "k", "л", "l", "м", "m", "н", "n", "о", "o", "п", "p", "р", "r", "с", "s", "т", "t", "у", "u",
	"ф", "f", "х", "kh", "ц", "ts", "ч", "ch", "ш", "sh", "щ", "sch", "ъ", "", "ы", "y", "ь", "", "э", "e", "ю", "yu", "я", "ya")

// typeKeyOf is the key a name gives, "type" when it gives none.
func typeKeyOf(name string) string {
	key := slug(cyrillic.Replace(strings.ToLower(name)))
	if len(key) > 32 {
		key = key[:32]
	}
	if !typeKeyRe.MatchString(key) {
		return "type"
	}
	return key
}

// freeTypeKey numbers a made-up key that another type has. The same name twice stays a conflict.
func freeTypeKey(all Types, t TaskType) string {
	if o, taken := all.Find(t.Key); t.Key != "type" && (!taken || strings.EqualFold(o.Label, t.Label)) {
		return t.Key
	}
	for n := 1; ; n++ {
		key := t.Key[:min(len(t.Key), 28)] + "_" + strconv.Itoa(n)
		if _, ok := all.Find(key); !ok {
			return key
		}
	}
}

// OrderTypes puts the named types first, in the order given; the others follow as they were.
func OrderTypes(ctx context.Context, r AdminRepo, keys []string, author string) error {
	return r.Write(ctx, func(atx AdminTx) error {
		tx := atx.TypeTx()
		all, err := tx.Types(ctx)
		if err != nil {
			return err
		}
		next := make(Types, 0, len(all))
		for _, k := range keys {
			t, ok := all.Find(k)
			if !ok {
				return i18n.NotFound("err.type.not_found", k)
			}
			if !slices.Contains(next.Keys(), k) {
				next = append(next, t)
			}
		}
		for _, t := range all {
			if !slices.Contains(keys, t.Key) {
				next = append(next, t)
			}
		}
		if slices.Equal(next.Keys(), all.Keys()) {
			return nil
		}
		names := make([]string, len(next))
		for i, t := range next {
			names[i] = t.Label
			if err := tx.SaveType(ctx, t, i); err != nil {
				return err
			}
		}
		return atx.Audit(ctx, author, "type", Ev("au.types_ordered", strings.Join(names, ", ")))
	})
}
