package view

import (
	"encoding/json"

	"github.com/menkar-dev/doska/internal/service"
)

// Структуры отчётов держат модель задачи; в JSON она уходит через service.TaskDTO. Зеркала повторяют
// поля и их порядок — ответ прежний.

func (t WaitingTask) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Task   *service.TaskDTO `json:"task"`
		Reason string           `json:"reason"`
	}{service.NewTaskDTO(t.Task), t.Reason})
}

func (t BlockerTask) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Task    *service.TaskDTO `json:"task"`
		Blocked []int64          `json:"blocked"`
	}{service.NewTaskDTO(t.Task), t.Blocked})
}

func (d Dashboard) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Who           string                `json:"who"`
		Mine          []*service.TaskDTO    `json:"mine"`
		MineTotal     int                   `json:"mine_total"`
		WaitingTotal  int                   `json:"waiting_total"`
		BlockersTotal int                   `json:"blockers_total"`
		WaitingOnMe   []WaitingTask         `json:"waiting_on_me"`
		Blockers      []BlockerTask         `json:"blockers"`
		MineCounts    []DashCount           `json:"mine_counts"`
		BoardCounts   []DashCount           `json:"board_counts"`
		Sprints       []*service.SprintDTO  `json:"active_sprints"`
		Releases      []*service.VersionDTO `json:"next_releases"`
	}{d.Who, service.NewTaskDTOs(d.Mine), d.MineTotal, d.WaitingTotal, d.BlockersTotal, d.WaitingOnMe, d.Blockers,
		d.MineCounts, d.BoardCounts, d.Sprints, d.Releases})
}

func (it RoadmapItem) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Epic       *service.TaskDTO `json:"epic"`
		Start      string           `json:"start"`
		End        string           `json:"end,omitempty"`
		StartFrom  string           `json:"start_from"`
		EndFrom    string           `json:"end_from"`
		Children   int              `json:"children"`
		Done       int              `json:"done"`
		Points     int              `json:"points"`
		DonePoints int              `json:"done_points"`
		Overdue    bool             `json:"overdue"`
	}{service.NewTaskDTO(it.Epic), it.Start, it.End, it.StartFrom, it.EndFrom, it.Children, it.Done, it.Points, it.DonePoints, it.Overdue})
}
