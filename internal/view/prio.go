package view

import (
	"fmt"

	"github.com/menkar-dev/doska/internal/i18n"
)

// priorityName — подпись приоритета 0–3 на языке lang (ключи prio.<n> каталога); вне шкалы — пусто.
func PriorityName(lang string, p int) string {
	if p < 0 || p > 3 {
		return ""
	}
	return i18n.Tr(lang, fmt.Sprintf("prio.%d", p))
}

func PriorityEn(p int) string { return PriorityName(i18n.DefaultLng, p) }
