package view

import (
	_ "embed"
	"encoding/json"
	"sort"
	"strings"
)

// Представления по ролям: готовые наборы полей и глубина журнала для get_task.
// Сами наборы — данные в readviews.json.

//go:embed readviews.json
var readViewsJSON []byte

type readView struct {
	Fields     []string `json:"fields"`
	Comments   int      `json:"comments"`    // последних комментариев любого автора
	Reports    []string `json:"reports"`     // роли: последний комментарий каждой (AuthorHasRole)
	MaxText    int      `json:"max_text"`    // обрезка description
	CommentMax int      `json:"comment_max"` // обрезка текстов комментариев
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

// AuthorHasRole: роль автора — из пула агентов; у имени без роли в пуле (в том числе старого и удалённого) — по
// виду claude-<роль> или claude-<роль>-<суффикс>.
func AuthorHasRole(author, role string, roleOf map[string]string) bool {
	if r := roleOf[author]; r != "" {
		return r == role
	}
	a := strings.ToLower(author)
	return a == "claude-"+role || strings.HasPrefix(a, "claude-"+role+"-")
}
