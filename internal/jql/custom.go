package jql

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// A custom field is named by its key or its name. System names are refused to it, and names are unique,
// so the order system name, key, name is never ambiguous.
func findCustom(defs []issue.FieldDef, name string) *issue.FieldDef {
	return matchCustom(defs, name, false)
}

func matchCustom(defs []issue.FieldDef, name string, archived bool) *issue.FieldDef {
	low := strings.ToLower(name)
	if fieldByName[low] != nil || fieldBySort[low] != nil {
		return nil
	}
	for i := range defs {
		if defs[i].Archived == archived && defs[i].Key == low {
			return &defs[i]
		}
	}
	for i := range defs {
		if defs[i].Archived == archived && strings.EqualFold(defs[i].Name, name) {
			return &defs[i]
		}
	}
	return nil
}

// custom is nil for a rule of an extension: its grammar has the system fields only.
func (c *jqlCompiler) custom(ctx context.Context, t jqlTok) (*issue.FieldDef, error) {
	if c.rule != nil || c.q == nil {
		return nil, nil
	}
	if !c.loaded {
		defs, err := store.CustomFieldDefs(ctx, c.q)
		if err != nil {
			return nil, err
		}
		c.defs, c.loaded = slices.DeleteFunc(slices.Clone(defs), func(d issue.FieldDef) bool { return !d.VisibleTo(ctx) }), true
	}
	d := findCustom(c.defs, t.S)
	if a := matchCustom(c.defs, t.S, true); d == nil && a != nil {
		// a broken saved query is still shown with names, not with what it stores
		if c.rw == nil || c.rw.toID || c.rw.sight != nil {
			return nil, jqlErr(t.pos, "err.jql.field_archived", a.Name)
		}
		d = a
	}
	// the key is the only part of a definition that goes into the SQL text
	if d != nil && !issue.ValidFieldKey(d.Key) {
		return nil, nil
	}
	return d, nil
}

// storeKey keeps a saved query alive when the field is renamed.
func (c *jqlCompiler) storeKey(t jqlTok, d *issue.FieldDef) {
	if c.rw != nil && c.rw.toID && t.S != d.Key {
		c.rw.edits = append(c.rw.edits, edit{t.pos - 1, t.end, d.Key})
	}
}

// A saved query keeps a chosen option by id, as it keeps a status: a rename does not break it.
const storedOption = "#opt:"

func (c *jqlCompiler) storeOption(v jqlVal, o issue.FieldOption, stored bool) {
	switch {
	case c.rw == nil || c.rw.sight != nil:
	case c.rw.toID && !stored:
		c.rw.edits = append(c.rw.edits, edit{v.pos - 1, v.end, storedOption + o.ID})
	case !c.rw.toID && stored:
		c.rw.edits = append(c.rw.edits, edit{v.pos - 1, v.end, QuoteJQL(o.Name)})
	}
}

func customText(key string) string { return "(t.custom ->> '" + key + "')" }

func customFilter(d issue.FieldDef) jqlFieldFn {
	return func(ctx context.Context, c *jqlCompiler, name, op string, vals []jqlVal, pos int) (string, []any, error) {
		col := customText(d.Key)
		if op == "empty" || op == "not empty" {
			return emptyCond(op, "NOT jsonb_exists(t.custom, '"+d.Key+"')"), nil, nil
		}
		// containment is what the GIN index of custom serves
		contains := func(v any) (string, []any, error) {
			b, err := json.Marshal(map[string]any{d.Key: v})
			return "t.custom @> ?::jsonb", []any{string(b)}, err
		}
		refuse := func() (string, []any, error) {
			return "", nil, jqlErr(pos, "err.jql.custom_ops", name, d.Type, strings.ToUpper(op))
		}
		for _, v := range vals {
			if strings.ContainsRune(v.s, 0) {
				return "", nil, jqlErr(v.pos, "err.field.chars", name)
			}
		}
		equality := slices.Contains([]string{"=", "!=", "in", "not in"}, op)
		ordered := slices.Contains([]string{">", ">=", "<", "<="}, op)
		switch d.Type {
		case issue.TypeSelect, issue.TypeMultiselect:
			if !equality {
				return refuse()
			}
			return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
				ref, stored := v.s, false
				if !v.quoted && !v.fn {
					ref, stored = strings.CutPrefix(v.s, storedOption)
				}
				o, ok := d.Option(ref)
				if !ok {
					return "", nil, jqlErr(v.pos, "err.jql.custom_option", name, v.s, optionNames(d))
				}
				c.storeOption(v, o, stored)
				if d.Type == issue.TypeMultiselect {
					return contains([]string{o.ID})
				}
				return contains(o.ID)
			})
		case issue.TypeUser:
			if !equality {
				return refuse()
			}
			return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
				switch {
				case v.fn && v.s != "currentuser":
					return "", nil, jqlErr(v.pos, "err.jql.assignee_func", v.s, name)
				case v.fn || v.isMe():
					return contains(issue.Me(ctx).Author)
				}
				c.note(func(f *store.JQLFacts) { f.Free = true })
				return contains(v.person())
			})
		case issue.TypeText, issue.TypeLink:
			c.note(func(f *store.JQLFacts) { f.Free = true })
			for _, v := range vals {
				if v.fn {
					return "", nil, jqlErr(v.pos, "err.jql.custom_func", name, v.s)
				}
			}
			switch {
			case op == "~" || op == "!~":
				s := strings.ToLower(strings.TrimSpace(vals[0].s))
				if s == "" {
					return "", nil, jqlErr(vals[0].pos, "err.jql.empty_search")
				}
				cond, args := store.TextMatch("ulower("+col+")", s)
				if op == "!~" {
					cond = jqlNot(cond)
				}
				return cond, args, nil
			case equality:
				return anyOf(op, vals, func(v jqlVal) (string, []any, error) { return contains(v.s) })
			}
			return refuse()
		case issue.TypeNumber:
			if !equality && !ordered {
				return refuse()
			}
			number := func(v jqlVal) (string, error) {
				n, ok := issue.CanonNumber(v.s)
				if !ok {
					return "", jqlErr(v.pos, "err.jql.custom_number", name, v.s)
				}
				return n, nil
			}
			if ordered {
				n, err := number(vals[0])
				return col + "::numeric " + op + " ?::numeric", []any{n}, err
			}
			return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
				n, err := number(v)
				if err != nil {
					return "", nil, err
				}
				return contains(json.RawMessage(n))
			})
		case issue.TypeDate:
			if !equality && !ordered {
				return refuse()
			}
			day := func(v jqlVal) (string, error) {
				at, _, err := c.when(v)
				return at.Format(store.DateLayout), err
			}
			if ordered {
				s, err := day(vals[0])
				// ISO dates sort as text
				return col + ` COLLATE "C" ` + op + " ?", []any{s}, err
			}
			return anyOf(op, vals, func(v jqlVal) (string, []any, error) {
				s, err := day(v)
				if err != nil {
					return "", nil, err
				}
				return contains(s)
			})
		}
		return refuse()
	}
}

func optionNames(d issue.FieldDef) string {
	var names []string
	for _, o := range d.Config.Options {
		if !o.Archived {
			names = append(names, o.Name)
		}
	}
	return strings.Join(names, ", ")
}

func (g *Suggester) customFields(ctx context.Context) ([]issue.FieldDef, error) {
	all, err := g.repo.CustomFields(ctx)
	return slices.DeleteFunc(slices.Clone(all), func(d issue.FieldDef) bool { return d.Archived || !d.VisibleTo(ctx) }), err
}

func customClass(typ string) fieldClass {
	switch typ {
	case issue.TypeText, issue.TypeLink:
		return fcCustomText
	case issue.TypeNumber, issue.TypeDate:
		return fcCustomOrdered
	}
	return fcEnum
}

func (g *Suggester) suggestCustomValues(ctx context.Context, d issue.FieldDef, sep string) ([]SuggestItem, error) {
	var out []SuggestItem
	switch d.Type {
	case issue.TypeSelect, issue.TypeMultiselect:
		for _, o := range d.Config.Options {
			if !o.Archived {
				out = append(out, SuggestItem{Text: o.Name, Insert: QuoteJQL(o.Name) + sep, Kind: "value", Color: o.Color, Named: true})
			}
		}
	case issue.TypeDate:
		out = append(out, dateFuncs()...)
	case issue.TypeUser:
		out = append(out, userFunc())
		as, err := g.repo.Assignees(ctx, true)
		if err != nil {
			return nil, err
		}
		for _, a := range as {
			out = append(out, SuggestItem{Text: a.Name, Insert: QuoteJQL(a.Name) + sep, Kind: "value", Category: "assignee", Hint: assigneeHint(a), alt: a.Display})
		}
	}
	return out, nil
}

// Empty last in either direction. A select sorts by the place of the option in the definition, a multiselect by its first.
func customOrder(d issue.FieldDef) []jqlOrderTerm {
	col := customText(d.Key)
	empty := jqlOrderTerm{expr: col + " IS NULL", nullFlag: true}
	switch d.Type {
	case issue.TypeNumber:
		return []jqlOrderTerm{empty, {expr: col + "::numeric"}}
	case issue.TypeSelect, issue.TypeMultiselect:
		id := col
		if d.Type == issue.TypeMultiselect {
			id = "(t.custom -> '" + d.Key + "' ->> 0)"
		}
		// the subquery does not depend on the row: Postgres reads the options once
		return []jqlOrderTerm{empty, {expr: "array_position(ARRAY(SELECT o.v ->> 'id' FROM fields cfd, jsonb_array_elements(cfd.config -> 'options') " +
			"WITH ORDINALITY o(v, n) WHERE cfd.key = '" + d.Key + "' ORDER BY o.n), " + id + ")"}}
	}
	return []jqlOrderTerm{empty, {expr: col, text: true}}
}
