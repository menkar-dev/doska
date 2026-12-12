package i18n

import (
	"errors"
)

// ErrNotFound и ErrInvalid различают 404 и 400 в REST и понятный текст в MCP.
var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid request")
	// ErrConflict — правка опиралась на устаревшее состояние или требует
	// подтверждения (409).
	ErrConflict = errors.New("conflict")
	// ErrForbidden — действие не по праву вызывающего (403).
	ErrForbidden = errors.New("forbidden")
)
