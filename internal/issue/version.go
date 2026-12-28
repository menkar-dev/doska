package issue

// Модель домена без JSON-тегов, форма наружу — service.VersionDTO.
type Version struct {
	ID          int64
	Project     string
	Name        string
	Description string
	StartDate   string
	ReleaseDate string
	Status      string
	ReleasedAt  string
	// Прогресс: отменённые не считаются ни в итог, ни в готовое.
	Tasks       int
	Done        int
	Open        int
	Points      int
	DonePoints  int
	Unestimated int
	Overdue     bool
}

// Percent — доля готовых SP (а без оценок — доля готовых задач).
func (v *Version) Percent() int {
	if v.Points > 0 {
		return v.DonePoints * 100 / v.Points
	}
	if v.Tasks > 0 {
		return v.Done * 100 / v.Tasks
	}
	return 0
}

func (v *Version) MarkOverdue(today string) {
	v.Overdue = v.Status == "unreleased" && v.ReleaseDate != "" && v.ReleaseDate < today
}
