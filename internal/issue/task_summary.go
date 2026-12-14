package issue

import (
	"sort"

	"github.com/menkar-dev/doska/internal/workflow"
)

type Summary struct {
	PointsByStatus  map[string]int
	PointsByProject map[string]int
	Remaining       int // всё незакрытое
	Unestimated     int
	Open            int
	// ByStatus — то же, что PointsByStatus, с подписями и в порядке категорий.
	ByStatus []StatusPoints
	// ArchivedProjects — посчитаны ли задачи проектов в архиве.
	ArchivedProjects bool
}

type StatusPoints struct {
	Key      string
	Label    string
	Color    string
	Category string
	Points   int
}

// Summarize — итоги по заданному списку: так шапка бэклога считает ровно то, что показывает список.
func Summarize(tasks []*Task, archivedProjects bool) *Summary {
	sum := &Summary{PointsByStatus: map[string]int{}, PointsByProject: map[string]int{}, ByStatus: []StatusPoints{},
		ArchivedProjects: archivedProjects}
	idx := map[string]int{}
	for _, t := range tasks {
		p := 0
		if t.Points != nil {
			p = *t.Points
		}
		sum.PointsByStatus[t.Status] += p
		k := t.Status + "\x1f" + t.StatusLabel
		if i, ok := idx[k]; ok {
			sum.ByStatus[i].Points += p
		} else {
			idx[k] = len(sum.ByStatus)
			sum.ByStatus = append(sum.ByStatus, StatusPoints{t.Status, t.StatusLabel, t.StatusColor, t.Category, p})
		}
		if workflow.IsClosed(t.Category) {
			continue
		}
		sum.Open++
		sum.Remaining += p
		proj := t.Project
		if proj == "" {
			proj = "—"
		}
		sum.PointsByProject[proj] += p
		if t.Points == nil && t.Subtasks == nil {
			sum.Unestimated++
		}
	}
	catPos := map[string]int{}
	for i, c := range workflow.Categories {
		catPos[c.Key] = i
	}
	sort.SliceStable(sum.ByStatus, func(i, j int) bool {
		return catPos[sum.ByStatus[i].Category] < catPos[sum.ByStatus[j].Category]
	})
	return sum
}
