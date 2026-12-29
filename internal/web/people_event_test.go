package web

import (
	"testing"

	"github.com/menkar-dev/doska/internal/service"
)

func TestNamedEvent(t *testing.T) {
	p := service.People{"leo": {Name: "Sam Lee"}}
	for in, want := range map[string]string{
		"Assignee: leo → bot":    "Assignee: Sam Lee → bot",
		"Исполнитель: — → leo":   "Исполнитель: — → Sam Lee",
		"Title: leo → bot":       "Title: leo → bot",
		"Assignee: leonid → leo": "Assignee: leonid → Sam Lee",
	} {
		if got := namedEvent(p, in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
