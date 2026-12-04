package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// DOSKA-84: серверные тексты — английские. Пользовательские данные (имена статусов, меток,
// полей, владелец) исключаются, подписи типов/приоритетов/категорий идут из каталога.

// cyrillicIn обходит значение JSON рекурсивно и возвращает пути строк с кириллицей.
func cyrillicIn(v any, path string, out *[]string) {
	switch x := v.(type) {
	case string:
		if cyrillic.MatchString(x) {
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
	for _, tt := range taskTypes {
		en, ru := typeNameLang("en", tt.Key), typeNameLang("ru", tt.Key)
		if en == "" || ru == "" || en == ru || cyrillic.MatchString(en) || !cyrillic.MatchString(ru) {
			t.Errorf("тип %s: en=%q ru=%q", tt.Key, en, ru)
		}
		if tt.Label != en || typeLabel(tt.Key) != en {
			t.Errorf("тип %s: список кода %q, ожидали подпись каталога %q", tt.Key, tt.Label, en)
		}
	}
	for p := 0; p <= 3; p++ {
		en, ru := priorityName("en", p), priorityName("ru", p)
		if en == "" || ru == "" || en == ru || cyrillic.MatchString(en) || !cyrillic.MatchString(ru) {
			t.Errorf("приоритет P%d: en=%q ru=%q", p, en, ru)
		}
	}
	if priorityName("en", 4) != "" || priorityName("en", -1) != "" {
		t.Error("приоритет вне шкалы должен быть без подписи")
	}
	for _, c := range categories {
		en, ru := tr("en", "cat."+c.Key), tr("ru", "cat."+c.Key)
		if en == "cat."+c.Key || ru == "cat."+c.Key || en == ru || cyrillic.MatchString(en) || c.Label != en {
			t.Errorf("категория %s: en=%q ru=%q список=%q", c.Key, en, ru, c.Label)
		}
	}
	if typeNameLang("en", "custom") != "custom" || categoryLabel("custom") != "custom" {
		t.Error("незнакомый ключ должен возвращаться как есть")
	}
}

// TestFreshSeedAndErrorsAreEnglish — свежая база: процесс и статусы из сида английские,
// отказы API и ошибки хранилища — английские.
func TestFreshSeedAndErrorsAreEnglish(t *testing.T) {
	st, err := openMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	if _, err := st.CreateProject(ctx, ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	wfs, err := st.Workflows(ctx)
	if err != nil || len(wfs) == 0 {
		t.Fatalf("процессы: %v %v", wfs, err)
	}
	for _, w := range wfs {
		if cyrillic.MatchString(w.Name) {
			t.Errorf("имя процесса из сида: %q", w.Name)
		}
		for _, s := range w.Statuses {
			if cyrillic.MatchString(s.Label) {
				t.Errorf("подпись статуса из сида: %q", s.Label)
			}
		}
	}
	// Отказы хранилища.
	_, errs := map[string]error{}, []error{}
	_, e1 := st.Create(ctx, NewTask{Title: "", Project: "infra", Author: "test"})
	_, e2 := st.Create(ctx, NewTask{Title: "x", Project: "nope", Author: "test"})
	_, e3 := st.Get(ctx, 999)
	bad := 4
	_, e4 := st.Create(ctx, NewTask{Title: "x", Project: "infra", Points: &bad, Author: "test"})
	errs = append(errs, e1, e2, e3, e4)
	for i, e := range errs {
		if e == nil || cyrillic.MatchString(e.Error()) {
			t.Errorf("ошибка %d: %v", i+1, e)
		}
	}
}
