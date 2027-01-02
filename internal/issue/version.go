package issue

// No JSON tags: service.VersionDTO is the outward form.
type Version struct {
	ID          int64
	Project     string
	Name        string
	Description string
	StartDate   string
	ReleaseDate string
	Status      string
	ReleasedAt  string
	// Cancelled ones count neither in total nor in done.
	Tasks       int
	Done        int
	Open        int
	Points      int
	DonePoints  int
	Unestimated int
	Overdue     bool
}

// Without estimates it goes by the number of issues.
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
