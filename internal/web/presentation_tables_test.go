package web

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

func TestAPIMetaCategories(t *testing.T) {
	srv := newTestServer(t)
	var meta struct {
		Categories []map[string]string `json:"categories"`
	}
	if err := json.Unmarshal(call(t, srv, "GET", "/api/meta", nil, 200), &meta); err != nil {
		t.Fatal(err)
	}
	want := []string{"backlog", "active", "waiting", "done", "cancelled"}
	if len(meta.Categories) != len(want) {
		t.Fatalf("категорий %d: %v", len(meta.Categories), meta.Categories)
	}
	for i, c := range meta.Categories {
		if c["key"] != want[i] || c["label"] != i18n.Tr(i18n.DefaultLng, "cat."+want[i]) || !strings.HasPrefix(c["color"], "#") {
			t.Errorf("категория %d: %v", i, c)
		}
		if c["color"] != workflow.CategoryColor(want[i]) {
			t.Errorf("цвет %s: %q", want[i], c["color"])
		}
	}
}
