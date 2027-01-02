package i18n

import (
	"errors"
)

// ErrNotFound and ErrInvalid are 404 and 400 in REST
var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid request")
	// 409: stale state, or a confirmation is needed
	ErrConflict = errors.New("conflict")
	// 403
	ErrForbidden = errors.New("forbidden")
)
