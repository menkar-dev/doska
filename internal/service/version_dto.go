package service

import "github.com/menkar-dev/doska/internal/issue"

type VersionDTO struct {
	ID          int64  `json:"id"`
	Project     string `json:"project"`
	Name        string `json:"name"`
	Description string `json:"description"`
	StartDate   string `json:"start_date,omitempty"`
	ReleaseDate string `json:"release_date,omitempty"`
	Status      string `json:"status"`
	ReleasedAt  string `json:"released_at,omitempty"`
	// cancelled ones count neither in the total nor in done
	Tasks       int  `json:"tasks"`
	Done        int  `json:"done"`
	Open        int  `json:"open"`
	Points      int  `json:"points"`
	DonePoints  int  `json:"done_points"`
	Unestimated int  `json:"unestimated"`
	Overdue     bool `json:"overdue,omitempty"`
	Percent     int  `json:"-"`
}

type VersionInputDTO struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	StartDate   *string `json:"start_date"`
	ReleaseDate *string `json:"release_date"`
	Author      string  `json:"author"`
	// 409 when it changed since then; empty skips the check
	IfSeen map[string]string `json:"if_seen,omitempty"`
}

type ReleaseInputDTO struct {
	MoveTo      string `json:"move_to"`
	ReleaseDate string `json:"release_date"` // empty: today, unless a date is set
	Author      string `json:"author"`
}

type ReleaseResultDTO struct {
	Version *VersionDTO `json:"version"`
	Moved   []issue.Ref `json:"moved"`
	MovedTo string      `json:"moved_to,omitempty"` // empty: the version is removed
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
