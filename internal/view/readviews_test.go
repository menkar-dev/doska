package view

import "testing"

func TestAuthorHasRole(t *testing.T) {
	for a, want := range map[string]bool{"claude-dev": true, "Claude-Dev": true, "claude-dev-2": true, "claude-developer": false, "dev": false, "claude": false} {
		if AuthorHasRole(a, "dev", nil) != want {
			t.Errorf("%s: ждали %v", a, want)
		}
	}
}
