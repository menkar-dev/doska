package view

import (
	_ "embed"
	"encoding/json"
	"sort"
	"strings"
)

// The views are data in readviews.json.

//go:embed readviews.json
var readViewsJSON []byte

type readView struct {
	Fields     []string `json:"fields"`
	Comments   int      `json:"comments"` // by any author
	Reports    []string `json:"reports"`  // the last comment of each role
	MaxText    int      `json:"max_text"`
	CommentMax int      `json:"comment_max"`
}

var readViews = func() map[string]readView {
	m := map[string]readView{}
	if err := json.Unmarshal(readViewsJSON, &m); err != nil {
		panic("readviews.json: " + err.Error())
	}
	return m
}()

func readViewNames() []string {
	out := make([]string, 0, len(readViews))
	for k := range readViews {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Without a role in the pool the claude-<role>[-<suffix>] pattern decides.
func AuthorHasRole(author, role string, roleOf map[string]string) bool {
	if r := roleOf[author]; r != "" {
		return r == role
	}
	a := strings.ToLower(author)
	return a == "claude-"+role || strings.HasPrefix(a, "claude-"+role+"-")
}
