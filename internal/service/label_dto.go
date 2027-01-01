package service

import "github.com/menkar-dev/doska/internal/issue"

type LabelDTO struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description,omitempty"`
	Usage       int    `json:"usage"`
	// issues of archived projects that the merge left alone
	Skipped int `json:"skipped_archived,omitempty"`
}

// A nil field means no change.
type LabelInputDTO struct {
	Key         string  `json:"key"`
	Name        *string `json:"name"`
	Color       *string `json:"color"`
	Description *string `json:"description"`
	Author      string  `json:"author"`
}

func labelDTO(l *issue.Label) *LabelDTO {
	return &LabelDTO{Key: l.Key, Name: l.Name, Color: l.Color, Description: l.Description, Usage: l.Usage}
}

func (in LabelInputDTO) model() issue.LabelInput {
	return issue.LabelInput{Key: in.Key, Name: in.Name, Color: in.Color, Description: in.Description, Author: in.Author}
}
