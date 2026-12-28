package store

import (
	"github.com/menkar-dev/doska/internal/issue"
)

func StrictUnmarshal(b []byte, v any) error { return issue.StrictUnmarshal(b, v) }
