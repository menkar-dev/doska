package i18n

import (
	"errors"
)

// ErrNotFound и ErrInvalid — 404 и 400 в REST
var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid request")
	// 409: устаревшее состояние или нужно подтверждение
	ErrConflict = errors.New("conflict")
	// 403
	ErrForbidden = errors.New("forbidden")
)
