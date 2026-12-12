package web

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/view"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
)

// серверные тексты — английские.

// cyrillicIn обходит значение JSON рекурсивно и возвращает пути строк с кириллицей.
func cyrillicIn(v any, path string, out *[]string) {
	switch x := v.(type) {
	case string:
		if i18n.Cyrillic.MatchString(x) {
			*out = append(*out, path+": "+x)
		}
	case []any:
		for i, e := range x {
			cyrillicIn(e, fmt.Sprintf("%s[%d]", path, i), out)
		}
	case map[string]any:
		for k, e := range x {
			cyrillicIn(e, path+"."+k, out)
		}
	}
}

func TestMCPToolsListAndInstructionsAreEnglish(t *testing.T) {
	srv := newTestServer(t)
	init := mcpCall(t, srv, "initialize", map[string]any{"protocolVersion": "2025-06-18",
		"capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})
	var bad []string
	cyrillicIn(init["instructions"], "instructions", &bad)
	tools := mcpCall(t, srv, "tools/list", map[string]any{})
	cyrillicIn(tools, "tools", &bad)
	if len(bad) > 0 {
		t.Fatalf("кириллица в MCP (%d): %s", len(bad), strings.Join(bad[:min(5, len(bad))], "\n"))
	}
	// Заготовки перечислений раскрыты везде.
	raw, _ := json.Marshal(tools)
	if strings.Contains(string(raw), "{types}") || strings.Contains(string(raw), "{points}") ||
		strings.Contains(string(raw), "{priorities}") || strings.Contains(string(raw), "{links}") ||
		strings.Contains(string(raw), "{categories}") || strings.Contains(string(raw), "{prioritynames}") {
		t.Fatal("в схемах инструментов осталась заготовка перечисления")
	}
	// ...и берутся из списков кода: шкала SP, типы, виды связей.
	for _, want := range []string{"1, 2, 3, 5, 8, 13", "task, bug, story, epic, subtask", "P0, P1, P2 or P3",
		"blocks, blocked_by, relates_to, parent_of, subtask_of, duplicates, duplicated_by", "P0 critical, P1 high, P2 normal, P3 low"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("в схемах нет перечисления %q", want)
		}
	}
	if ins := init["instructions"].(string); strings.Contains(ins, "{") {
		t.Errorf("в instructions осталась заготовка: %s", ins)
	}
}

// TestLabelsEnRu — подписи типов, приоритетов и категорий идут из каталога: en и ru разные,
// ключи в обоих каталогах есть, второго списка в коде нет.
func TestLabelsEnRu(t *testing.T) {
	for _, tt := range store.TaskTypes {
		en, ru := store.TypeNameLang("en", tt.Key), store.TypeNameLang("ru", tt.Key)
		if en == "" || ru == "" || en == ru || i18n.Cyrillic.MatchString(en) || !i18n.Cyrillic.MatchString(ru) {
			t.Errorf("тип %s: en=%q ru=%q", tt.Key, en, ru)
		}
		if tt.Label != en || store.TypeLabel(tt.Key) != en {
			t.Errorf("тип %s: список кода %q, ожидали подпись каталога %q", tt.Key, tt.Label, en)
		}
	}
	for p := 0; p <= 3; p++ {
		en, ru := view.PriorityName("en", p), view.PriorityName("ru", p)
		if en == "" || ru == "" || en == ru || i18n.Cyrillic.MatchString(en) || !i18n.Cyrillic.MatchString(ru) {
			t.Errorf("приоритет P%d: en=%q ru=%q", p, en, ru)
		}
	}
	if view.PriorityName("en", 4) != "" || view.PriorityName("en", -1) != "" {
		t.Error("приоритет вне шкалы должен быть без подписи")
	}
	for _, c := range workflow.Categories {
		en, ru := i18n.Tr("en", "cat."+c.Key), i18n.Tr("ru", "cat."+c.Key)
		if en == "cat."+c.Key || ru == "cat."+c.Key || en == ru || i18n.Cyrillic.MatchString(en) || c.Label != en {
			t.Errorf("категория %s: en=%q ru=%q список=%q", c.Key, en, ru, c.Label)
		}
	}
	if store.TypeNameLang("en", "custom") != "custom" || workflow.CategoryLabel("custom") != "custom" {
		t.Error("незнакомый ключ должен возвращаться как есть")
	}
}
