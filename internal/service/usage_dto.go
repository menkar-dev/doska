package service

type UsageRowDTO struct {
	Name  string
	Week  int
	Month int
}

// Rows are sorted from the most used to the least used; unused names are there with zeros.
type UsageGroupDTO struct {
	Key               string // screens, controls, agents
	MaxWeek, MaxMonth int
	Rows              []UsageRowDTO
}

type UsageReportDTO struct {
	Enabled       bool
	RetentionDays int
	Groups        []UsageGroupDTO
}
