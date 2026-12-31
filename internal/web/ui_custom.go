package web

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// a value longer than this is cut in a list cell and its hint
const cellMax = 200

// customColumn is a custom field as the lists show it.
type customColumn struct {
	jql.ApiField
	people service.People
}

func (a *app) customColumns(ctx context.Context, people service.People) []customColumn {
	fields, _ := a.svc.Fields().Registry(ctx, false)
	var out []customColumn
	for _, f := range fields {
		if f.Key != "" {
			out = append(out, customColumn{f, people})
		}
	}
	return out
}

func listCols(cs []customColumn) []jql.ListCol {
	var out []jql.ListCol
	for _, c := range cs {
		out = append(out, jql.ListCol{Key: c.Key, Label: c.Name, Order: c.Key, Num: c.FieldType == issue.TypeNumber, Hide: true, Custom: true})
	}
	return out
}

func (c customColumn) Cell(t *store.Task) string {
	raw := t.Values[c.Key]
	if len(raw) == 0 {
		return ""
	}
	var s string
	var ids []string
	switch {
	case c.FieldType == issue.TypeNumber:
		return string(raw)
	case c.FieldType == issue.TypeMultiselect && json.Unmarshal(raw, &ids) == nil:
		for i := range ids {
			ids[i] = c.option(ids[i])
		}
		s = strings.Join(ids, ", ")
	case json.Unmarshal(raw, &s) != nil:
		return ""
	case c.FieldType == issue.TypeSelect:
		s = c.option(s)
	case c.FieldType == issue.TypeUser:
		s = c.people.Name(s)
	}
	if r := []rune(s); len(r) > cellMax {
		return string(r[:cellMax]) + "…"
	}
	return s
}

func (c customColumn) option(id string) string {
	for _, o := range c.Options {
		if o.ID == id {
			return o.Name
		}
	}
	return id
}
