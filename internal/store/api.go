package store

import (
	"github.com/menkar-dev/doska/internal/issue"
)

// StrictUnmarshal — json.Unmarshal без неизвестных полей и без хвоста после
// значения; ошибка — понятная.
func StrictUnmarshal(b []byte, v any) error { return issue.StrictUnmarshal(b, v) }
