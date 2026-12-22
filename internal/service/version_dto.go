package service

import "github.com/menkar-dev/doska/internal/issue"

// JSON-форма DTO — контракт API, её стерегут эталоны.

// VersionDTO — версия наружу (REST, MCP, страницы, отчёты).
type VersionDTO struct {
	ID          int64  `json:"id"`
	Project     string `json:"project"`
	Name        string `json:"name"`
	Description string `json:"description"`
	StartDate   string `json:"start_date,omitempty"`
	ReleaseDate string `json:"release_date,omitempty"`
	Status      string `json:"status"` // unreleased | released
	ReleasedAt  string `json:"released_at,omitempty"`
	// Прогресс: отменённые не считаются ни в итог, ни в готовое.
	Tasks       int  `json:"tasks"`
	Done        int  `json:"done"`
	Open        int  `json:"open"`
	Points      int  `json:"points"`
	DonePoints  int  `json:"done_points"`
	Unestimated int  `json:"unestimated"`
	Overdue     bool `json:"overdue,omitempty"`
	// Percent — для шаблонов страниц; в JSON его не было.
	Percent int `json:"-"`
}

// VersionInputDTO — создание и правка версии, как их присылает клиент; nil — не трогать.
type VersionInputDTO struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	StartDate   *string `json:"start_date"`
	ReleaseDate *string `json:"release_date"`
	Author      string  `json:"author"`
	// IfSeen — значения полей, которые видел клиент: изменённое с тех пор — отказ 409. Пусто — без проверки.
	IfSeen map[string]string `json:"if_seen,omitempty"`
}

// ReleaseInputDTO — выпуск версии: MoveTo — номер или имя версии, "next" или "none".
type ReleaseInputDTO struct {
	MoveTo      string `json:"move_to"`
	ReleaseDate string `json:"release_date"` // пусто — сегодня (если дата не стояла)
	Author      string `json:"author"`
}

// ReleaseResultDTO — итог выпуска: версия после выпуска, перенесённый хвост и куда он ушёл.
type ReleaseResultDTO struct {
	Version *VersionDTO `json:"version"`
	Moved   []issue.Ref `json:"moved"`
	MovedTo string      `json:"moved_to,omitempty"` // имя версии или пусто — версия снята
}

func versionDTO(v *issue.Version) *VersionDTO {
	return &VersionDTO{ID: v.ID, Project: v.Project, Name: v.Name, Description: v.Description,
		StartDate: v.StartDate, ReleaseDate: v.ReleaseDate, Status: v.Status, ReleasedAt: v.ReleasedAt,
		Tasks: v.Tasks, Done: v.Done, Open: v.Open, Points: v.Points, DonePoints: v.DonePoints,
		Unestimated: v.Unestimated, Overdue: v.Overdue, Percent: v.Percent()}
}

func versionDTOs(vs []*issue.Version) []*VersionDTO {
	out := make([]*VersionDTO, len(vs))
	for i, v := range vs {
		out[i] = versionDTO(v)
	}
	return out
}

func (in VersionInputDTO) model() issue.VersionInput {
	return issue.VersionInput{Name: in.Name, Description: in.Description, StartDate: in.StartDate, ReleaseDate: in.ReleaseDate, Author: in.Author, IfSeen: in.IfSeen}
}

func (in ReleaseInputDTO) model() issue.ReleaseInput {
	return issue.ReleaseInput{MoveTo: in.MoveTo, ReleaseDate: in.ReleaseDate, Author: in.Author}
}
