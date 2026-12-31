package service

import (
	"encoding/json"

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
	Usage int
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
	Author    string                    `json:"author"`
}

func (in FieldInputDTO) model() issue.FieldInput {
	return issue.FieldInput{Key: in.Key, Type: in.Type, Name: in.Name, Options: in.Options, Min: (*string)(in.Min),
		Max: (*string)(in.Max), Multiline: in.Multiline, Pos: in.Pos, Archived: in.Archived, Author: in.Author}
}

func customField(d issue.FieldDef) jql.ApiField {
	f := jql.ApiField{JQL: d.Key, Names: []string{}, Key: d.Key, Name: d.Name, FieldType: d.Type,
		Min: json.Number(d.Config.Min), Max: json.Number(d.Config.Max), Multiline: d.Config.Multiline, Pos: d.Pos, Archived: d.Archived}
	for _, o := range d.Config.Options {
		f.Options = append(f.Options, jql.ApiOption{ID: o.ID, Name: o.Name, Color: o.Color, Archived: o.Archived})
	}
	return f
}
