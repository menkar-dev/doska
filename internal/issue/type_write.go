package issue

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Rights are not checked here: the service requires an administrator.

// TypeInput: nil — keep.
type TypeInput struct {
	Key               string
	Name, Icon, Color *string
	Level, Pos        *int
	Aliases           *[]string
	Author            string
}

type TypeTx interface {
	TypeReads
	InsertType(ctx context.Context, t TaskType, pos int) error
	// pos < 0 — keep the place
	SaveType(ctx context.Context, t TaskType, pos int) error
	DeleteType(ctx context.Context, key string) error
	// how many issues have the type and how many projects name it in their set
	TypeUse(ctx context.Context, key string) (issues, projects int, err error)
	SetProjectTypes(ctx context.Context, project string, set ProjectTypes) error
}

const (
	maxTypeName = 40
	maxAliases  = 10
	maxIcon     = 2000
)

var typeKeyRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

func TypeSubject(key string) string { return "type:" + key }

var iconElements = []string{"path", "circle", "rect", "line", "polyline", "polygon", "ellipse"}

var iconAttrs = []string{"d", "cx", "cy", "r", "rx", "ry", "x", "y", "x1", "y1", "x2", "y2", "width", "height", "points",
	"fill", "stroke", "stroke-width", "stroke-linecap", "stroke-linejoin", "transform"}

var iconValueRe = regexp.MustCompile(`^[#A-Za-z0-9 .,()+-]*$`)

// CheckIcon accepts plain shapes only: the icon goes into the pages as markup.
func CheckIcon(body string) error {
	bad := i18n.Invalid("err.type.icon", strings.Join(iconElements, ", "))
	if len(body) > maxIcon {
		return bad
	}
	d := xml.NewDecoder(strings.NewReader(body))
	open := false
	for {
		tok, err := d.RawToken()
		if errors.Is(err, io.EOF) {
			if open {
				return bad
			}
			return nil
		}
		if err != nil {
			return bad
		}
		switch x := tok.(type) {
		case xml.StartElement:
			if open || x.Name.Space != "" || !slices.Contains(iconElements, x.Name.Local) {
				return bad
			}
			open = true
			for _, a := range x.Attr {
				if a.Name.Space != "" || !slices.Contains(iconAttrs, a.Name.Local) || !iconValueRe.MatchString(a.Value) ||
					strings.Contains(strings.ToLower(a.Value), "url") {
					return bad
				}
			}
		case xml.EndElement:
			if !open {
				return bad
			}
			open = false
		case xml.CharData:
			if strings.TrimSpace(string(x)) != "" {
				return bad
			}
		default:
			return bad
		}
	}
}

func (in TypeInput) apply(t *TaskType) error {
	if in.Name != nil {
		name, err := CheckName(i18n.Key("err.w.type_name"), *in.Name, maxTypeName)
		if err != nil {
			return err
		}
		t.Label = name
	}
	if in.Color != nil {
		color, err := NormColor(*in.Color)
		if err != nil {
			return err
		}
		t.Color = color
	}
	if in.Icon != nil {
		body := strings.TrimSpace(*in.Icon)
		if err := CheckIcon(body); err != nil {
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
	if t.Key == "" {
		if s := slug(*in.Name); s != "" {
			t.Key = s
		}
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
		level := t.Level
		if err := in.apply(&t); err != nil {
			return err
		}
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
			if level == LevelStandard && len(all.OfLevel(LevelStandard)) == 1 {
				return i18n.Conflict("err.conflict.type_last_standard", t)
			}
		}
		pos := -1
		if in.Pos != nil {
			pos = *in.Pos
		}
		if err := tx.SaveType(ctx, t, pos); err != nil {
			return err
		}
		return atx.Audit(ctx, in.Author, TypeSubject(key), Ev("au.type_changed", key))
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
		if t.Level == LevelStandard && len(all.OfLevel(LevelStandard)) == 1 {
			return i18n.Conflict("err.conflict.type_last_standard", t)
		}
		if err := tx.DeleteType(ctx, key); err != nil {
			return err
		}
		return atx.Audit(ctx, author, TypeSubject(key), Ev("au.type_deleted", key))
	})
}

// SetProjectTypes replaces the set of a project; an empty one brings every type back.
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
		if set.Default != "" {
			if set.Default, err = all.Norm(set.Default); err != nil {
				return err
			}
			if !slices.Contains(keys, set.Default) {
				return i18n.Invalid("err.type.default_outside", set.Default)
			}
		}
		if err := tx.SetProjectTypes(ctx, project, set); err != nil {
			return err
		}
		list := strings.Join(keys, ", ")
		if list == "" {
			list = "—"
		}
		return atx.Audit(ctx, author, ProjectSubject(project), Ev("au.project_types", list))
	})
}
