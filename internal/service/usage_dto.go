package service

type UsageRowDTO struct {
	Name  string
	Week  int
	Month int
}

// Rows go from the most used to the least.
type UsageGroupDTO struct {
	Key               string // screens, controls, agents
	MaxWeek, MaxMonth int
	Rows              []UsageRowDTO
	Unused            []string
}

type UsageReportDTO struct {
	Enabled       bool
	RetentionDays int
	Groups        []UsageGroupDTO
}
