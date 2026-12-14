package store

import "github.com/menkar-dev/doska/internal/issue"

// Учёт времени: имена правил из internal/issue; запросы журнала работ — в worklog_repo.go, сценарии — в
// internal/issue, права и сборка ответа — в service.WorklogService.

const maxHours = issue.MaxHours

// HoursToMin — часы в целые минуты.
func HoursToMin(h float64) int { return issue.HoursToMin(h) }

func minToHours(m int) float64 { return issue.MinToHours(m) }

// Worklog — запись журнала работ; модель живёт в internal/issue.
type Worklog = issue.Worklog

// evWorkLogged — ключ записи о списанном времени: лента задачи прячет её, время видно вкладкой Time.
const evWorkLogged = issue.EvWorkLogged

// LogWorkInput — списание времени.
type LogWorkInput = issue.LogWorkInput
