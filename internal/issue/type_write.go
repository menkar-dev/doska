package issue

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// The service requires an administrator; rights are not checked here.

// nil keeps the value.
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
	// pos < 0 keeps the place
	SaveType(ctx context.Context, t TaskType, pos int) error
	DeleteType(ctx context.Context, key string) error
	// issues with the type and projects that name it in their set
	TypeUse(ctx context.Context, key string) (issues, projects int, err error)
	// only projects in use count: the set of an archived one cannot change
	DefaultOf(ctx context.Context, key string) (int, error)
	SetProjectTypes(ctx context.Context, project string, set ProjectTypes) error
}

const (
	maxTypeName = 40
	maxAliases  = 10
)

var typeKeyRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

func TypeSubject(key string) string { return "type:" + key }

// pos is -1 when the place stays.
func (in TypeInput) apply(t *TaskType) (pos int, err error) {
	if err := setName(&t.Label, in.Name, i18n.Key("err.w.type_name"), maxTypeName); err != nil {
		return 0, err
	}
	if in.Name != nil {
		t.Label = standardName(t.Key, t.Label)
	}
	if err := setColor(&t.Color, in.Color); err != nil {
		return 0, err
	}
	if in.Icon != nil {
		if t.Icon, err = iconOf(strings.TrimSpace(*in.Icon), t.Icon); err != nil {
			return 0, err
		}
	}
	if in.Level != nil && (*in.Level < LevelSub || *in.Level > LevelTop) {
		return 0, i18n.Invalid("err.type.level")
	}
	setTo(&t.Level, in.Level)
	pos = -1
	if err := setPos(&pos, in.Pos); err != nil {
		return 0, err
	}
	setTo(&t.Archived, in.Archived)
	if in.Aliases != nil {
		t.Aliases = []string{}
		for _, a := range *in.Aliases {
			a = strings.ToLower(strings.TrimSpace(a))
			if a == "" || slices.Contains(t.Aliases, a) {
				continue
			}
			if len([]rune(a)) > maxTypeName || len(t.Aliases) == maxAliases {
				return 0, i18n.Invalid("err.type.aliases", maxAliases, maxTypeName)
			}
			t.Aliases = append(t.Aliases, a)
		}
	}
	return pos, nil
}

// The catalogue translates the stored name of a built-in type, so any language of it maps to that.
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

// The old name stays as an alias so searches by it still work.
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
	pos, err := in.apply(&t)
	if err != nil {
		return "", err
	}
	err = r.Write(ctx, func(atx AdminTx) error {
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
		if err := tx.InsertType(ctx, t, pos); err != nil {
			return err
		}
		return record(ctx, atx, in.Author, TypeSubject(t.Key), Ev("au.type_created", t.Key, t.Level))
	})
	return t.Key, err
}

func typeNotFound(key string) error { return i18n.NotFound("err.type.not_found", key) }

func loadType(ctx context.Context, tx TypeTx, key string) (Types, TaskType, error) {
	all, err := tx.Types(ctx)
	t, ok := all.Find(key)
	if err == nil && !ok {
		err = typeNotFound(key)
	}
	return all, t, err
}

func UpdateType(ctx context.Context, r AdminRepo, key string, in TypeInput) error {
	return r.Write(ctx, func(atx AdminTx) error {
		tx := atx.TypeTx()
		all, t, err := loadType(ctx, tx, key)
		if err != nil {
			return err
		}
		level, archived, label := t.Level, t.Archived, t.Label
		pos, err := in.apply(&t)
		if err != nil {
			return err
		}
		keepOldName(&t, label)
		if err := typeWordsFree(all, t); err != nil {
			return err
		}
		if t.Level != level {
			// the hierarchy of its issues was checked for the old level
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
		if err := tx.SaveType(ctx, t, pos); err != nil {
			return err
		}
		e := archiveEvent(archived, t.Archived, Ev("au.type_archived", key), Ev("au.type_restored", key), Ev("au.type_changed", key))
		if t.Level != level {
			e = Ev("au.type_level", key, level, t.Level)
		}
		return record(ctx, atx, in.Author, TypeSubject(key), e)
	})
}

// Only a type nothing uses.
func DeleteType(ctx context.Context, r AdminRepo, key, author string) error {
	return r.Write(ctx, func(atx AdminTx) error {
		tx := atx.TypeTx()
		all, t, err := loadType(ctx, tx, key)
		if err != nil {
			return err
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
		return record(ctx, atx, author, TypeSubject(key), Ev("au.type_deleted", key))
	})
}

// At least one type stays in the set, with one default.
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
		return record(ctx, atx, author, ProjectSubject(project), Ev("au.project_types", strings.Join(keys, ", ")))
	})
}

// "type" when the name gives none.
func typeKeyOf(name string) string {
	key := latinSlug(name)
	if len(key) > 32 {
		key = key[:32]
	}
	if !typeKeyRe.MatchString(key) {
		return "type"
	}
	return key
}

// Numbers a generated key that is taken. The same name twice stays a conflict.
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

func OrderTypes(ctx context.Context, r AdminRepo, keys []string, author string) error {
	return r.Write(ctx, func(atx AdminTx) error {
		tx := atx.TypeTx()
		all, err := tx.Types(ctx)
		if err != nil {
			return err
		}
		var once []string
		for _, k := range keys {
			if !slices.Contains(once, k) {
				once = append(once, k)
			}
		}
		next, err := reorder(all, func(t TaskType) string { return t.Key }, once, typeNotFound)
		if err != nil {
			return err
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
		return record(ctx, atx, author, "type", Ev("au.types_ordered", strings.Join(names, ", ")))
	})
}
