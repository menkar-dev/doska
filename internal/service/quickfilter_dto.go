package service

import "github.com/menkar-dev/doska/internal/issue"

type QuickDTO struct {
	ID          int64  `json:"id"`
	Project     string `json:"project"` // empty: shared by the workspace
	Name        string `json:"name"`
	Description string `json:"description"`
	JQL         string `json:"jql"`
	Position    int    `json:"position"`

	stored string // statuses by number; the board filters by this
}

// the query that selects issues
func (q QuickDTO) Query() string { return q.stored }

// A nil field means no change.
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
