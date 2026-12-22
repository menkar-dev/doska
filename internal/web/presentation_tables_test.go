package web

import (
	"bytes"
	"context"
	"encoding/json"
	"html/template"
	"os"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// таблицы представления — категории и иконки типов — живут в одном месте.

func TestAPIMetaCategoriesDOSKA141(t *testing.T) {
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

// Прежний вид иконки — снимок вывода старого шаблона (цепочка eq): форма SVG не должна измениться.
func TestTypeIconSnapshotDOSKA141(t *testing.T) {
	base, err := template.New("").Funcs(funcs).Funcs(storeFuncs(nil)).Funcs((*app)(nil).rightFuncs(context.Background())).Funcs(langFuncs("en", i18n.FallbackNames("en"))).ParseFS(webFS, "web/layout.html")
	if err != nil {
		t.Fatal(err)
	}
	const head = `<svg viewBox="0 0 14 14" aria-hidden="true"><rect width="14" height="14" rx="3"/>`
	task := `<path d="M4 5h6M4 7.5h6M4 10h3.5" fill="none" stroke="#fff" stroke-width="1.5" stroke-linecap="round"/>`
	cases := []struct{ typ, color, body string }{
		{"task", "#3d7be6", task},
		{"bug", "#d9443a", `<circle cx="7" cy="7" r="3.2" fill="#fff"/>`},
		{"story", "#2f9e6a", `<path d="M4.5 3.5h5v7.5L7 9.2l-2.5 1.8z" fill="#fff"/>`},
		{"epic", "#8146d8", `<path d="M8 2.5 4 8h3l-1 3.5L10 6H7z" fill="#fff"/>`},
		{"subtask", "#3b93cf", `<rect x="3" y="3" width="5" height="5" rx="1" fill="none" stroke="#fff" stroke-width="1.3"/><rect x="6" y="6" width="5" height="5" rx="1" fill="#fff"/>`},
		{"zork", "#3d7be6", task}, // незнакомый тип — иконка по умолчанию
	}
	for _, c := range cases {
		var b bytes.Buffer
		if err := base.ExecuteTemplate(&b, "type-icon", c.typ); err != nil {
			t.Fatal(err)
		}
		got := b.String()
		if !strings.Contains(got, head+c.body+`</svg>`) {
			t.Errorf("%s: форма SVG изменилась: %s", c.typ, got)
		}
		if !strings.Contains(got, `style="--ti:`+c.color+`"`) {
			t.Errorf("%s: цвет %s не из таблицы: %s", c.typ, c.color, got)
		}
	}
}

func TestNoTypeIconChainInTemplatesDOSKA141(t *testing.T) {
	ents, err := webFS.ReadDir("web")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".html") {
			continue
		}
		raw, _ := webFS.ReadFile("web/" + e.Name())
		for _, ty := range []string{"bug", "story", "epic", "subtask"} {
			if strings.Contains(string(raw), `eq . "`+ty+`"`) {
				t.Errorf("%s: цепочка eq . %q осталась", e.Name(), ty)
			}
		}
	}
	css, _ := os.ReadFile("web/static/style.css")
	if strings.Contains(string(css), ".ti-bug") {
		t.Error("цвета типов остались в CSS")
	}
}
