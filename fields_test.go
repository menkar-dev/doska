package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Перечни, собранные из реестра, совпадают с прежними рукописными (DOSKA-93): они попадают в тексты
// ошибок и в описание search_tasks.
func TestFieldRegistryGeneratedLists(t *testing.T) {
	if want := "project, status, category, type, label, assignee, priority, sprint, fixVersion, text, title, " +
		"description, created, updated, resolved, due, key, parent, estimate, blocked"; jqlFieldNames != want {
		t.Errorf("поля: %q", jqlFieldNames)
	}
	if want := "rank, priority, created, updated, key, due, status, category, estimate, type, assignee, project, title, resolved"; jqlOrderNames != want {
		t.Errorf("сортировки: %q", jqlOrderNames)
	}
	var cols, words, sug []string
	for _, c := range listCols {
		cols = append(cols, c.Key)
	}
	for _, w := range cmdWords {
		words = append(words, w.name)
	}
	for _, f := range suggestFields {
		sug = append(sug, f.name)
	}
	if got := strings.Join(cols, " "); got != "id summary state priority assignee sp updated" {
		t.Errorf("столбцы: %s", got)
	}
	if got := strings.Join(words, " "); got != "state for assignee priority sprint version tag untag type estimate parent" {
		t.Errorf("слова: %s", got)
	}
	if got := strings.Join(sug, " "); got != "project status category type label assignee priority sprint fixVersion parent blocked text title created updated resolved due estimate key description" {
		t.Errorf("подсказки: %s", got)
	}
	if len(jqlFields) != 34 || len(jqlOrder) != 19 {
		t.Errorf("имён: фильтр %d, сортировка %d", len(jqlFields), len(jqlOrder))
	}
}

// Новое поле — один дескриптор: его видят разбор JQL, ORDER BY, подсказки, столбцы списка и команды.
func TestFieldRegistryFakeDescriptor(t *testing.T) {
	saved := fieldRegistry
	t.Cleanup(func() { fieldRegistry = saved; rebuildFieldTables() })
	fieldRegistry = append(append([]fieldDesc{}, saved...), fieldDesc{
		Key: "zork", Names: []string{"zork", "zk"}, Type: "number", Class: fcNumber, Hint: "Fake field",
		Filter: jqlPoints, Sort: []string{"zork"}, Order: ordNum("t.points"),
		Col: &listCol{Key: "zk", Label: "Zork", Order: "zork"},
		Cmd: []cmdWord{{name: "zorkify", field: "estimate", hint: "Fake word", pos: 99}},
		Pos: fieldPos{Names: 50, Suggest: 50, Order: 50, Col: 50},
	})
	rebuildFieldTables()

	s, _ := jqlStore(t)
	q, err := compileJQL(s.db, s.d, "zk >= 3 ORDER BY zork DESC", time.Now())
	if err != nil {
		t.Fatalf("разбор: %v", err)
	}
	if !strings.Contains(q.Where, "t.points") || !strings.Contains(q.Order, "t.points") {
		t.Errorf("SQL: where %q order %q", q.Where, q.Order)
	}
	if _, err := compileJQL(s.db, s.d, "nosuch = 1", time.Now()); err == nil || !strings.Contains(err.Error(), "blocked, zork") {
		t.Errorf("перечень полей в ошибке: %v", err)
	}
	if r := sg(t, s, "zo|"); find(r, "zork") == nil {
		t.Errorf("поле в подсказках: %v", texts(r))
	}
	if r := sg(t, s, "zk |"); find(r, ">=") == nil {
		t.Errorf("операторы поля: %v", texts(r))
	}
	if r := sg(t, s, "x = 1 ORDER BY |"); find(r, "zork") == nil {
		t.Errorf("поле в ORDER BY: %v", texts(r))
	}
	if listCols[len(listCols)-1].Key != "zk" {
		t.Errorf("столбец: %+v", listCols)
	}
	if w := cmdWordOf("zorkify"); w == nil || w.field != "estimate" {
		t.Errorf("слово команды: %+v", w)
	}
	if r := cs(t, s, "|"); find(r, "zorkify") == nil {
		t.Errorf("слово в подсказках команды: %v", texts(r))
	}
}

func TestAPIFields(t *testing.T) {
	srv := newTestServer(t)
	var out struct {
		Fields []apiField `json:"fields"`
	}
	if err := json.Unmarshal(call(t, srv, "GET", "/api/fields", nil, 200), &out); err != nil {
		t.Fatal(err)
	}
	by := map[string]apiField{}
	for _, f := range out.Fields {
		by[f.Key] = f
	}
	if f := by["estimate"]; f.Type != "number" || !f.System || !f.Filter || f.Column != "sp" || len(f.Command) != 1 {
		t.Errorf("estimate: %+v", f)
	}
	if f := by["rank"]; f.Filter || len(f.Sort) != 1 {
		t.Errorf("rank: %+v", f)
	}
	var meta map[string]any
	json.Unmarshal(call(t, srv, "GET", "/api/meta", nil, 200), &meta)
	for _, k := range []string{"workflows", "categories", "link_types", "types", "points", "priorities", "projects", "labels"} {
		if _, ok := meta[k]; !ok {
			t.Errorf("/api/meta потерял ключ %s", k)
		}
	}
}
