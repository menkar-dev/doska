package issue

import (
	"maps"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// CheckSeen сверяет значения полей, которые видел клиент (if_seen), с нынешними: поле изменили после того, как
// правку открыли, — отказ, а не молчаливая перезапись. Пустой seen — без проверки.
func CheckSeen(seen, now map[string]string) error {
	norm := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
	for _, k := range slices.Sorted(maps.Keys(seen)) {
		v, ok := now[k]
		if !ok {
			return i18n.Invalid("err.body.unknown_field", "if_seen."+k)
		}
		if norm(v) != norm(seen[k]) {
			return i18n.Conflict("err.conflict.seen", k)
		}
	}
	return nil
}
