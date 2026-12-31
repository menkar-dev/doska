package issue

import (
	"context"
	"slices"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Rights and whether the project exists are checked by the service.

// nil flag — as it is without the configuration of this scope; Pos 0 — the default place.
type ScreenInputField struct {
	Key      string `json:"key"`
	OnCreate *bool  `json:"on_create"`
	OnView   *bool  `json:"on_view"`
	Required *bool  `json:"required"`
	Pos      int    `json:"pos"`
}

// Fields is everything configured for the scope: an empty list removes the configuration.
type ScreenInput struct {
	Project, Type string
	Fields        []ScreenInputField
	Author        string
}

func screenRows(rows []ScreenRow, custom []FieldDef, in ScreenInput, visible func(FieldDef) bool) ([]ScreenRow, error) {
	inherited := slices.DeleteFunc(slices.Clone(rows), func(r ScreenRow) bool { return r.Project == in.Project && r.Type == in.Type })
	base := map[string]ScreenField{}
	for _, f := range ResolveScreen(inherited, custom, in.Project, in.Type) {
		base[f.Key] = f
	}
	seen := map[string]bool{}
	var out []ScreenRow
	for _, x := range in.Fields {
		f, ok := base[x.Key]
		if !ok {
			// a field nobody may see in the project answers as no field
			if slices.ContainsFunc(custom, func(d FieldDef) bool { return d.Key == x.Key && !d.Archived && !d.In(in.Project) && visible(d) }) {
				return nil, i18n.Invalid("err.field.not_in_project", x.Key, in.Project)
			}
			return nil, i18n.Invalid("err.screen.unknown", x.Key)
		}
		if seen[x.Key] {
			return nil, i18n.Invalid("err.screen.twice", x.Key)
		}
		seen[x.Key] = true
		if x.Pos < 0 || x.Pos > 1_000_000 {
			return nil, i18n.Invalid("err.field.pos")
		}
		row := ScreenRow{Project: in.Project, Type: in.Type, Field: x.Key, OnCreate: f.OnCreate, OnView: f.OnView, Required: f.Required, Pos: x.Pos}
		if x.Pos == 0 && f.Source != "builtin" {
			row.Pos = f.Pos
		}
		set := func(dst *bool, v *bool) {
			if v != nil {
				*dst = *v
			}
		}
		set(&row.OnView, x.OnView)
		set(&row.OnCreate, x.OnCreate)
		set(&row.Required, x.Required)
		if f.Locked {
			if !row.OnView || f.Creatable && !row.OnCreate || !row.Required {
				return nil, i18n.Invalid("err.screen.locked", x.Key)
			}
		} else {
			if x.OnCreate != nil && *x.OnCreate && !f.Creatable {
				return nil, i18n.Invalid("err.screen.not_on_create", x.Key)
			}
			if x.Required != nil && *x.Required && !f.Requirable {
				return nil, i18n.Invalid("err.screen.not_requirable", x.Key)
			}
			// what is asked for has to be on the form
			if row.Required && x.OnCreate == nil {
				row.OnCreate = true
			}
			if row.Required && !row.OnCreate {
				return nil, i18n.Invalid("err.screen.required_off_create", x.Key)
			}
		}
		out = append(out, row)
	}
	return out, nil
}

func ErrSimpleScreen(project string) error { return i18n.Invalid("err.screen.simple", project) }

func SetScreen(ctx context.Context, r AdminRepo, in ScreenInput) error {
	return r.Write(ctx, func(tx AdminTx) error {
		ft := tx.FieldTx()
		rows, err := ft.ScreenRows(ctx)
		if err != nil {
			return err
		}
		custom, err := ft.CustomFields(ctx)
		if err != nil {
			return err
		}
		next, err := screenRows(rows, custom, in, func(d FieldDef) bool { return d.VisibleTo(ctx) })
		if err != nil {
			return err
		}
		if err := ft.ReplaceScreen(ctx, in.Project, in.Type, next); err != nil {
			return err
		}
		return tx.Audit(ctx, in.Author, "screen:"+in.Project+":"+in.Type, Ev("au.screen_changed", OptStr(in.Project), OptStr(in.Type)))
	})
}
