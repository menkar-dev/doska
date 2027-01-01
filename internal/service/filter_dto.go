package service

import "github.com/menkar-dev/doska/internal/issue"

type FilterDTO struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	JQL       string `json:"jql"`
	Author    string `json:"author"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`

	stored string // statuses by number; Counts reads this one
}

// A nil field means no change.
type FilterInputDTO struct {
	Name   *string `json:"name"`
	JQL    *string `json:"jql"`
	Author string  `json:"author"`
}

func FilterOf(f *issue.SavedFilter) *FilterDTO {
	if f == nil {
		return nil
	}
	return &FilterDTO{ID: f.ID, Name: f.Name, JQL: f.JQL, Author: f.Author, CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt}
}

func (in FilterInputDTO) model() issue.FilterInput {
	return issue.FilterInput{Name: in.Name, JQL: in.JQL, Author: in.Author}
}
