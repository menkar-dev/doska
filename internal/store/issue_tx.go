package store

import "github.com/menkar-dev/doska/internal/issue"

// NewTask — вход создания; правила и сценарий живут в internal/issue.
type NewTask = issue.NewTask

// issueTx — чтения настройки и пунктов списков DoR/DoD для правил переходов (rules.go); q — запросчик единицы работы.
type issueTx struct{ q Querier }
