package web

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/store"
)

type fieldRow struct {
	Key    string
	Custom *customRow
}

type customRow struct {
	Key, Name, Type string
	Kind, Input     string // kind of issue.js
	Current         string
	Text            string
	Empty           bool
	Options         []customOption
	Chosen          []customOption
}

type customOption struct {
	Value, Label, Color string
	Selected            bool
}

func (a *app) customDefs(ctx context.Context) []jql.ApiField {
	all, err := a.svc.Fields().Registry(ctx, false)
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(all, func(f jql.ApiField) bool { return f.Key == "" })
}

// Rows in screen order, and which body sections are on the screen.
func (a *app) issueFields(ctx context.Context, d *store.TaskDetail) (rows []fieldRow, desc, refs bool) {
	screen := d.Resolved
	if screen == nil {
		screen = issue.ResolveScreen(nil, nil, d.Project, d.Type)
	}
	defs := map[string]jql.ApiField{}
	for _, f := range a.customDefs(ctx) {
		defs[f.Key] = f
	}
	var people []string
	for _, f := range screen {
		switch {
		case !f.OnView || f.Key == "title":
		case f.Key == "description":
			desc = true
		case f.Key == "refs":
			refs = true
		case strings.HasPrefix(f.Key, "cf_"):
			def, ok := defs[f.Key]
			if !ok {
				continue
			}
			if def.FieldType == issue.TypeUser && people == nil {
				people = a.fieldPeople(ctx, d.Project)
			}
			rows = append(rows, fieldRow{Key: f.Key, Custom: customValue(def, d.Values[f.Key], people)})
		default:
			rows = append(rows, fieldRow{Key: f.Key})
		}
	}
	return rows, desc, refs
}

func (a *app) fieldPeople(ctx context.Context, project string) []string {
	out := []string{}
	people, err := a.svc.Fields().People(ctx, project)
	if err != nil {
		return out
	}
	for _, p := range people {
		out = append(out, p.Author)
	}
	return out
}

func customValue(def jql.ApiField, raw json.RawMessage, people []string) *customRow {
	c := &customRow{Key: def.Key, Name: def.Name, Type: def.FieldType, Kind: "input", Input: "text", Empty: raw == nil}
	var s string
	_ = json.Unmarshal(raw, &s)
	switch def.FieldType {
	case issue.TypeNumber:
		c.Input, c.Current = "number", string(raw)
		c.Text = c.Current
	case issue.TypeText:
		c.Current, c.Text = s, s
		if def.Multiline {
			c.Input = "textarea"
		}
	case issue.TypeDate:
		c.Input, c.Current, c.Text = "date", s, s
	case issue.TypeLink:
		c.Input, c.Current, c.Text = "url", s, s
	case issue.TypeUser:
		c.Kind, c.Text = "list", s
		if s != "" && !slices.Contains(people, s) {
			c.Options = append(c.Options, customOption{Value: s, Label: s, Selected: true})
		}
		for _, p := range people {
			c.Options = append(c.Options, customOption{Value: p, Label: p, Selected: p == s})
		}
	case issue.TypeSelect, issue.TypeMultiselect:
		var chosen []string
		c.Kind = "list"
		if def.FieldType == issue.TypeMultiselect {
			c.Kind = "multi"
			_ = json.Unmarshal(raw, &chosen)
		} else if s != "" {
			chosen = []string{s}
		}
		for _, o := range def.Options {
			x := customOption{Value: o.ID, Label: o.Name, Color: o.Color, Selected: slices.Contains(chosen, o.ID)}
			if x.Selected {
				c.Chosen = append(c.Chosen, x)
			}
			if !o.Archived || x.Selected {
				c.Options = append(c.Options, x)
			}
		}
		c.Empty = len(c.Chosen) == 0
	}
	return c
}

// app.js shows those the chosen screen asks for.
type createField struct {
	Key, Name, Type string
	Multiline       bool
	Options         []customOption
}

// screens tells whether project and type change anything in the form.
func (a *app) createFields(ctx context.Context) (out []createField, screens bool) {
	for _, d := range a.customDefs(ctx) {
		c := createField{Key: d.Key, Name: d.Name, Type: d.FieldType, Multiline: d.Multiline}
		for _, o := range d.Options {
			if !o.Archived {
				c.Options = append(c.Options, customOption{Value: o.ID, Label: o.Name})
			}
		}
		out = append(out, c)
	}
	configured, err := a.svc.Fields().Configured(ctx)
	return out, len(out) > 0 || err == nil && configured
}
