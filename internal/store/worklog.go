package store

import "github.com/menkar-dev/doska/internal/issue"

const maxHours = issue.MaxHours

func HoursToMin(h float64) int { return issue.HoursToMin(h) }

func minToHours(m int) float64 { return issue.MinToHours(m) }

type Worklog = issue.Worklog

// The task feed hides this entry: the time is shown on the Time tab.
const evWorkLogged = issue.EvWorkLogged

type LogWorkInput = issue.LogWorkInput
