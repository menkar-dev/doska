//go:build !prod

package i18n

import (
	"regexp"
)

var Cyrillic = regexp.MustCompile(`[\x{0400}-\x{04FF}]`)
