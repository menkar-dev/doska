package view

import (
	_ "embed"
	"encoding/json"
	"sort"
	"strings"

	"github.com/menkar-dev/doska/internal/store"
)

// Представления по ролям: готовые наборы полей и глубина журнала для get_task.
// Сами наборы — данные в readviews.json.

//go:embed readviews.json
var readViewsJSON []byte

type readView struct {
	Fields     []string `json:"fields"`
	Comments   int      `json:"comments"`    // последних комментариев любого автора
	Reports    []string `json:"reports"`     // роли: последний комментарий каждой (автор claude-<роль>)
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

// AuthorHasRole: автор — claude-<роль> или claude-<роль>-<суффикс> (несколько экземпляров роли).
func AuthorHasRole(author, role string) bool {
	a := strings.ToLower(author)
	return a == "claude-"+role || strings.HasPrefix(a, "claude-"+role+"-")
}

// lastReportIdx — индексы последнего комментария каждой роли в журнале.
func lastReportIdx(log []store.Entry, roles []string) []int {
	var out []int
	for _, role := range roles {
		for i := len(log) - 1; i >= 0; i-- {
			if log[i].Kind == "comment" && log[i].DeletedAt == "" && AuthorHasRole(log[i].Author, role) {
				out = append(out, i)
				break
			}
		}
	}
	return out
}
