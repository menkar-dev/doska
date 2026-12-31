package service

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/jql"
)

// FieldBoundDTO takes a number or a string; "" removes the bound.
type FieldBoundDTO string

func (b *FieldBoundDTO) UnmarshalJSON(raw []byte) error {
	if len(raw) > 0 && raw[0] == '"' {
		var s string
		err := json.Unmarshal(raw, &s)
		*b = FieldBoundDTO(s)
		return err
	}
	*b = FieldBoundDTO(raw)
	return nil
}

// FieldRowDTO is a line of the list of fields in the settings.
type FieldRowDTO struct {
	jql.ApiField
	Usage   int
	UsageBy map[string]int
}

// FieldProjectsDTO tells a projects that was not sent from null, which is all projects.
type FieldProjectsDTO struct {
	Sent bool
	Keys []string // nil — all projects
}

func (p *FieldProjectsDTO) UnmarshalJSON(raw []byte) error {
	p.Sent = true
	return json.Unmarshal(raw, &p.Keys)
}

func (p FieldProjectsDTO) model() *[]string {
	if !p.Sent {
		return nil
	}
	return &p.Keys
}

type FieldInputDTO struct {
	Key       string                    `json:"key"`
	Type      string                    `json:"type"`
	Name      *string                   `json:"name"`
	Options   *[]issue.FieldOptionInput `json:"options"`
	Min       *FieldBoundDTO            `json:"min"`
	Max       *FieldBoundDTO            `json:"max"`
	Multiline *bool                     `json:"multiline"`
	Pos       *int                      `json:"pos"`
	Archived  *bool                     `json:"archived"`
	Projects  FieldProjectsDTO          `json:"projects"`
	Author    string                    `json:"author"`
	// the definition as the editor saw it; a part that was changed since refuses the write
	IfSeen *FieldSeenDTO `json:"if_seen"`
}

type FieldSeenDTO struct {
	Name      *string                   `json:"name"`
	Options   *[]issue.FieldOptionInput `json:"options"`
	Min       *FieldBoundDTO            `json:"min"`
	Max       *FieldBoundDTO            `json:"max"`
	Multiline *bool                     `json:"multiline"`
	Projects  FieldProjectsDTO          `json:"projects"`
}

// only the parts that were given are compared
func (s *FieldSeenDTO) model() map[string]string {
	if s == nil {
		return nil
	}
	var name string
	var c issue.FieldConfig
	if s.Name != nil {
		name = *s.Name
	}
	if s.Options != nil {
		for _, o := range *s.Options {
			c.Options = append(c.Options, issue.FieldOption(o))
		}
	}
	bound := func(b *FieldBoundDTO) string {
		if b == nil {
			return ""
		}
		n, ok := issue.CanonNumber(string(*b))
		if !ok {
			return string(*b)
		}
		return n
	}
	c.Min, c.Max = bound(s.Min), bound(s.Max)
	c.Multiline = s.Multiline != nil && *s.Multiline
	c.Projects, c.Limited = s.Projects.Keys, s.Projects.Keys != nil
	all := issue.FieldSeen(name, c)
	for key, given := range map[string]bool{"name": s.Name != nil, "options": s.Options != nil, "min": s.Min != nil, "max": s.Max != nil, "multiline": s.Multiline != nil, "projects": s.Projects.Sent} {
		if !given {
			delete(all, key)
		}
	}
	return all
}

type FieldOrderDTO struct {
	Keys   []string `json:"keys"`
	Author string   `json:"author"`
}

func (in FieldInputDTO) model() issue.FieldInput {
	return issue.FieldInput{Key: in.Key, Type: in.Type, Name: in.Name, Options: in.Options, Min: (*string)(in.Min),
		Max: (*string)(in.Max), Multiline: in.Multiline, Pos: in.Pos, Archived: in.Archived, Projects: in.Projects.model(), Author: in.Author, Seen: in.IfSeen.model()}
}

// customField names only the projects the reader sees.
func customField(ctx context.Context, d issue.FieldDef) jql.ApiField {
	f := jql.ApiField{JQL: d.Key, Names: []string{}, Key: d.Key, Name: d.Name, FieldType: d.Type,
		Min: json.Number(d.Config.Min), Max: json.Number(d.Config.Max), Multiline: d.Config.Multiline, Pos: d.Pos, Archived: d.Archived}
	if d.Config.Limited {
		keys := slices.DeleteFunc(append([]string{}, d.Config.Projects...), func(p string) bool { return !issue.CanSee(ctx, p) })
		f.Projects = &keys
	}
	for _, o := range d.Config.Options {
		f.Options = append(f.Options, jql.ApiOption{ID: o.ID, Name: o.Name, Color: o.Color, Archived: o.Archived})
	}
	if !d.Archived {
		f.Filter, f.Sort, f.Column, f.Command = true, []string{d.Key}, d.Key, []string{d.Key}
	}
	return f
}
