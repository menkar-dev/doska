package web

import "github.com/menkar-dev/doska/internal/store"

// searchPage — ответ /search в конверте: Count — число найденных (total).
type searchPage struct {
	Tasks  []*store.Task `json:"items"`
	Count  int           `json:"total"`
	Points int           `json:"points"`
	JQL    string        `json:"jql"`
}
