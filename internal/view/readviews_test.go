package view

import (
	"strings"
	"testing"
)

func viewHeads(out map[string]any) []string {
	var r []string
	for _, e := range logOf(out) {
		r = append(r, strings.Fields(e.(map[string]any)["text"].(string))[0])
	}
	return r
}

func TestAuthorHasRole(t *testing.T) {
	for a, want := range map[string]bool{"claude-dev": true, "Claude-Dev": true, "claude-dev-2": true, "claude-developer": false, "dev": false, "claude": false} {
		if AuthorHasRole(a, "dev", nil) != want {
			t.Errorf("%s: ждали %v", a, want)
		}
	}
}

func logOf(out map[string]any) []any {
	l, _ := out["log"].([]any)
	return l
}
