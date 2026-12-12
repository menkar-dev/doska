package app

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// ключ удалённого статуса Blocked записан один раз — константой
// legacyBlockedKey; в прочих несистемных .go его нет ни в сравнениях, ни в SQL.
func TestLegacyBlockedKeyDefinedOnce(t *testing.T) {
	files := goSources()
	// сравнение со статусом по литералу: EqualFold(..., "blocked") и status = 'blocked'
	re := regexp.MustCompile(`EqualFold\([^)]*"blocked"\)|status\s*=\s*'blocked'`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || filepath.Base(f) == "schema.go" || filepath.Base(f) == "seed.go" {
			continue // миграция №25 и сид — историческая запись
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if filepath.Base(f) == "jql.go" && strings.Contains(line, `val, "blocked"`) {
				continue // флаг is: blocked, не ключ статуса
			}
			if re.MatchString(line) {
				t.Errorf("%s:%d: литерал ключа blocked вместо legacyBlockedKey: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
	if store.LegacyBlockedKey != "blocked" {
		t.Errorf("legacyBlockedKey = %q", store.LegacyBlockedKey)
	}
}
