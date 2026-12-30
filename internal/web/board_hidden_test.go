package web

import (
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/store"
)

func TestHiddenSearchURL(t *testing.T) {
	query := func(u string) string {
		v, err := url.Parse(u)
		if err != nil {
			t.Fatal(err)
		}
		return v.Query().Get("jql")
	}
	few := []*store.Task{{Key: "ALP-1"}, {Key: "ALP-2"}}
	if got := query(hiddenSearchURL("alpha", "", few, []string{"todo"})); got != "key in (ALP-1, ALP-2)" {
		t.Fatalf("few: %q", got)
	}
	var many []*store.Task
	for i := range 400 {
		many = append(many, &store.Task{Key: "ALP-" + strconv.Itoa(i)})
	}
	got := query(hiddenSearchURL("alpha", "7", many, []string{"todo", "done"}))
	if len(got) > jql.JqlMaxLen || !strings.HasPrefix(got, `project = "alpha" AND status in (todo, done)`) || !strings.HasSuffix(got, "sprint = 7") {
		t.Fatalf("many: %q", got)
	}
}
