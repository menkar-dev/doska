package web

import "github.com/menkar-dev/doska/internal/store"

type searchPage struct {
	Tasks  []*store.Task `json:"items"`
	Count  int           `json:"total"`
	Points int           `json:"points"`
	JQL    string        `json:"jql"`
}
