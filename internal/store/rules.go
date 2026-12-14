package store

// Правила переходов по чеклистам DoR/DoD живут в internal/issue (CheckTransition); здесь —
// типы отказов для адаптеров и чтение настройки списков, на котором правила держатся.

import (
	"github.com/menkar-dev/doska/internal/issue"
)

type (
	UnmetList = issue.UnmetList
	WarnError = issue.WarnError
)
