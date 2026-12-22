package service

import "github.com/menkar-dev/doska/internal/issue"

// JSON-форма DTO — контракт API, её стерегут эталоны.

// FilterDTO — сохранённый фильтр наружу.
type FilterDTO struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	JQL       string `json:"jql"`
	Author    string `json:"author"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`

	stored string // запрос с номерами статусов: по нему считает Counts
}

// FilterInputDTO — запись фильтра, как её присылает клиент; nil-поле — «не менять».
type FilterInputDTO struct {
	Name   *string `json:"name"`
	JQL    *string `json:"jql"`
	Author string  `json:"author"`
}

// FilterOf — модель фильтра в DTO; nil остаётся nil (поиск без сохранённого фильтра).
func FilterOf(f *issue.SavedFilter) *FilterDTO {
	if f == nil {
		return nil
	}
	return &FilterDTO{ID: f.ID, Name: f.Name, JQL: f.JQL, Author: f.Author, CreatedAt: f.CreatedAt, UpdatedAt: f.UpdatedAt}
}

func (in FilterInputDTO) model() issue.FilterInput {
	return issue.FilterInput{Name: in.Name, JQL: in.JQL, Author: in.Author}
}
