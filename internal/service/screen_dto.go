package service

import "github.com/menkar-dev/doska/internal/issue"

type ScreenFieldDTO struct {
	Key string `json:"key"`
	// only of custom fields
	Name       string `json:"name,omitempty"`
	FieldType  string `json:"field_type,omitempty"`
	OnCreate   bool   `json:"on_create"`
	OnView     bool   `json:"on_view"`
	Required   bool   `json:"required"`
	Pos        int    `json:"pos"`
	Locked     bool   `json:"locked"`
	Creatable  bool   `json:"creatable"`
	Requirable bool   `json:"requirable"`
	Source     string `json:"source"`
}

type ScreenDTO struct {
	Project string `json:"project"`
	Type    string `json:"type"`
	// whether this very project and type has a configuration of its own
	Own bool `json:"own"`
	// the order differs from the built-in one
	Ordered bool             `json:"ordered"`
	Fields  []ScreenFieldDTO `json:"fields"`
}

type ScreenInputDTO struct {
	Project string                   `json:"-"`
	Type    string                   `json:"-"`
	Fields  []issue.ScreenInputField `json:"fields"`
	Author  string                   `json:"author"`
}

func screenDTO(project, typ string, own bool, screen issue.Screen) *ScreenDTO {
	out := &ScreenDTO{Project: project, Type: typ, Own: own, Fields: []ScreenFieldDTO{}}
	for _, f := range screen {
		out.Fields = append(out.Fields, ScreenFieldDTO{Key: f.Key, Name: f.Name, FieldType: f.Type, OnCreate: f.OnCreate, OnView: f.OnView,
			Required: f.Required, Pos: f.Pos, Locked: f.Locked, Creatable: f.Creatable, Requirable: f.Requirable, Source: f.Source})
	}
	return out
}
