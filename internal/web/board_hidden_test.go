package web

import (
	"net/url"
	"strconv"
	"testing"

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
	board := store.Filter{Project: "alpha", Sprint: "7"}
	few := []*store.Task{{Key: "ALP-1", Status: "todo"}, {Key: "ALP-2", Status: "todo"}}
	if got := query(hiddenSearchURL(board, few)); got != "key in (ALP-1, ALP-2)" {
		t.Fatalf("few: %q", got)
	}
	many := func(category string) (out []*store.Task) {
		for i := range 400 {
			out = append(out, &store.Task{Key: "ALP-" + strconv.Itoa(i), Status: "or", Category: category})
		}
		return out
	}
	want := `project = "alpha" AND status in ("or") AND sprint = 7`
	if got := query(hiddenSearchURL(board, many("active"))); got != want {
		t.Fatalf("many: %q", got)
	}
	if u := hiddenSearchURL(board, many("done")); u != "" {
		t.Fatalf("old done issues would be added: %q", u)
	}
	board.IncludeArchived = true
	if got := query(hiddenSearchURL(board, many("done"))); got != want {
		t.Fatalf("done with the old ones on the board: %q", got)
	}
	board.Also = []string{"priority = P0"}
	if u := hiddenSearchURL(board, many("active")); u != "" {
		t.Fatalf("a quick filter would be lost: %q", u)
	}
}
