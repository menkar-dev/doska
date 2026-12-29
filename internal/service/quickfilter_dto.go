package service

import "github.com/menkar-dev/doska/internal/issue"

type QuickDTO struct {
	ID          int64  `json:"id"`
	Project     string `json:"project"` // пусто — общий для пространства
	Name        string `json:"name"`
	Description string `json:"description"`
	JQL         string `json:"jql"`
	Position    int    `json:"position"`

	stored string // с номерами статусов: им фильтрует доска
}

// Запрос для выборки задач.
func (q QuickDTO) Query() string { return q.stored }

// nil-поле — «не менять»
type QuickInputDTO struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	JQL         *string `json:"jql"`
	Position    *int    `json:"position"`
	Author      string  `json:"author"`
}

func (in QuickInputDTO) model() issue.QuickInput {
	return issue.QuickInput{Name: in.Name, Description: in.Description, JQL: in.JQL, Position: in.Position, Author: in.Author}
}
