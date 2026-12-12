package app

import (
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

func TestFileSizePrecision(t *testing.T) {
	size := langFuncs(i18n.LangEN, nil)["fsize"].(func(int64) string)
	for n, want := range map[int64]string{500: "500 B", 1536: "1.5 KB", 20 << 10: "20 KB", 3 << 20: "3.0 MB"} {
		if got := size(n); got != want {
			t.Errorf("%d: %q, нужно %q", n, got, want)
		}
	}
}
