package web

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/store"
)

// legacyBlockedKey: no other non-system .go file has the key in comparisons or SQL.
func TestLegacyBlockedKeyDefinedOnce(t *testing.T) {
	files := goSources()
	re := regexp.MustCompile(`EqualFold\([^)]*"blocked"\)|status\s*=\s*'blocked'`)
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || filepath.Base(f) == "schema.go" {
			continue // migration 25 is a historical record
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if filepath.Base(f) == "jql.go" && strings.Contains(line, `val, "blocked"`) {
				continue // the "is: blocked" flag, not the status key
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
