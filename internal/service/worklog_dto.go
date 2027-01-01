package service

import "github.com/menkar-dev/doska/internal/issue"

type WorklogDTO struct {
	ID        int64   `json:"id"`
	TaskID    int64   `json:"task_id"`
	Author    string  `json:"author"`
	Minutes   int     `json:"minutes"`
	Hours     float64 `json:"hours"`
	Day       string  `json:"day"`
	Comment   string  `json:"comment,omitempty"`
	CreatedAt string  `json:"created_at"`
}

type LogWorkInputDTO struct {
	Time      string   `json:"time"` // "1h 30m"; or use Hours
	Hours     float64  `json:"hours"`
	Day       string   `json:"day"` // YYYY-MM-DD, today by default
	Comment   string   `json:"comment"`
	Remaining *float64 `json:"remaining_hours"` // nil: reduce by the logged time
	Author    string   `json:"author"`
}

func (in LogWorkInputDTO) model() issue.LogWorkInput {
	return issue.LogWorkInput{Time: in.Time, Hours: in.Hours, Day: in.Day, Comment: in.Comment, Remaining: in.Remaining, Author: in.Author}
}

func worklogDTO(w *issue.Worklog) *WorklogDTO {
	return &WorklogDTO{ID: w.ID, TaskID: w.TaskID, Author: w.Author, Minutes: w.Minutes, Hours: issue.MinToHours(w.Minutes),
		Day: w.Day, Comment: w.Comment, CreatedAt: w.CreatedAt}
}

func worklogDTOs(ws []*issue.Worklog) []*WorklogDTO {
	out := make([]*WorklogDTO, len(ws))
	for i, w := range ws {
		out[i] = worklogDTO(w)
	}
	return out
}
