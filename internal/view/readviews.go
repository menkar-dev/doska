package view

import (
	_ "embed"
	"encoding/json"
	"sort"
	"strings"
)

// Наборы — данные в readviews.json.

//go:embed readviews.json
var readViewsJSON []byte

type readView struct {
	Fields     []string `json:"fields"`
	Comments   int      `json:"comments"` // любого автора
	Reports    []string `json:"reports"`  // последний комментарий каждой роли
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

// Без роли в пуле — по виду claude-<роль>[-<суффикс>].
func AuthorHasRole(author, role string, roleOf map[string]string) bool {
	if r := roleOf[author]; r != "" {
		return r == role
	}
	a := strings.ToLower(author)
	return a == "claude-"+role || strings.HasPrefix(a, "claude-"+role+"-")
}
