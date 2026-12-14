package service

import "github.com/menkar-dev/doska/internal/issue"

// JSON-форма DTO — контракт API, её стерегут эталоны.

// LabelDTO — метка наружу.
type LabelDTO struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description,omitempty"`
	Usage       int    `json:"usage"`
	// Skipped — после слияния: задачи архивных проектов, которых оно не коснулось.
	Skipped int `json:"skipped_archived,omitempty"`
}

// LabelInputDTO — создание и правка метки, как их присылает клиент; nil-поле — «не менять».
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
