package main

import (
	"encoding/json"
	"os"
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
		by[f.JQL] = f
	}
	if f := by["estimate"]; !f.System || !f.Filter || f.Column != "sp" || len(f.Command) != 1 {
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

// DOSKA-143 (D10, D11): параметры пакетной правки, поля её панели и приведение типов REST — из реестра.
// Сверка с прежними рукописными перечнями: поведение не изменилось.
func TestBulkAndRestFromRegistryMatchLegacyLists(t *testing.T) {
	var names, panel []string
	for _, b := range bulkParams {
		names = append(names, b.Name)
	}
	for _, f := range bulkPanelFields() {
		panel = append(panel, f.Name)
	}
	if got, want := strings.Join(names, " "), "assignee priority sprint fix_version type estimate parent add_labels remove_labels"; got != want {
		t.Errorf("параметры пакетной правки: %s", got)
	}
	if got, want := strings.Join(panel, " "), "assignee priority sprint fix_version add_labels remove_labels"; got != want {
		t.Errorf("поля панели: %s", got)
	}
	if got, want := bulkNothingMsg(), "nothing to change: specify status/category, assignee, priority, sprint, fix_version, type, estimate, parent, add_labels or remove_labels"; got != want {
		t.Errorf("текст отказа:\n%s", got)
	}
	want := map[string]restKind{"priority": restString, "fix_version": restString, "sprint": restString,
		"estimate": restNumber, "value": restNumber, "estimate_hours": restNumber, "parent": restRef, "remaining_hours": restHours}
	if len(restFields) != len(want) {
		t.Errorf("приведение типов: %v", restFields)
	}
	for k, v := range want {
		if restFields[k] != v {
			t.Errorf("приведение %s: %v, ждали %v", k, restFields[k], v)
		}
	}
	for _, f := range registryJSON() {
		if f.JQL == "value" || f.JQL == "estimate_hours" || f.JQL == "remaining_hours" {
			t.Errorf("служебное поле %s попало в /api/fields", f.JQL)
		}
	}
}

// Поле, отмеченное как правимое пакетно и с приведением типа, видят проверка пакетной правки,
// панель и разбор тела REST.
func TestBulkAndRestFakeDescriptor(t *testing.T) {
	saved := fieldRegistry
	t.Cleanup(func() { fieldRegistry = saved; rebuildFieldTables() })
	fieldRegistry = append(append([]fieldDesc{}, saved...), fieldDesc{
		Key: "zork", Type: "number", Internal: true,
		Bulk: []bulkParam{{Name: "zork_n", Pos: 99, Panel: &bulkPanel{Size: 5, Ph: "bulk.sprint", Aria: "bulk.sprint_aria", What: "bf_sprint"}}},
		Rest: []restField{{"zork_n", restString}, {"zork_s", restNumber}},
	})
	rebuildFieldTables()

	if msg := bulkNothingMsg(); !strings.HasSuffix(msg, "remove_labels or zork_n") {
		t.Errorf("отказ пакетной правки не знает поля: %s", msg)
	}
	s, _ := jqlStore(t)
	if _, err := s.BulkEdit(t.Context(), BulkInput{IDs: []int64{1}, Author: "claude-a"}); err == nil || !strings.Contains(err.Error(), "or zork_n") {
		t.Errorf("BulkEdit без изменений: %v", err)
	}
	if p := bulkPanelFields(); p[len(p)-1].Name != "zork_n" {
		t.Errorf("панель: %+v", p)
	}
	raw := map[string]json.RawMessage{"zork_n": json.RawMessage("7"), "zork_s": json.RawMessage(`" 5 "`)}
	coerceREST(raw, restPatch)
	if string(raw["zork_n"]) != `"7"` || string(raw["zork_s"]) != "5" {
		t.Errorf("приведение: %s %s", raw["zork_n"], raw["zork_s"])
	}
}

// В обработке пакетной правки и приведении типов нет рукописных перечней имён полей: они в реестре.
func TestNoFieldNameListsOutsideRegistry(t *testing.T) {
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for file, banned := range map[string][]string{
		"api.go":   {`"fix_version", "sprint"`, `"estimate", "value"`},
		"store.go": {`"fix_version", "sprint"`, `"estimate", "value"`, `raw["remaining_hours"]`, "specify status/category, assignee"},
		"web/layout.html": {`name="add_labels"`, `name="remove_labels"`, `data-bulk-fields class="inline-form" title="{{tr "bulk.fields_hint"}}">
      <input`},
		"web/static/app.js": {"d.fix_version", "d.add_labels", "d.assignee"},
	} {
		src := read(file)
		for _, b := range banned {
			if strings.Contains(src, b) {
				t.Errorf("%s: рукописный перечень %s", file, b)
			}
		}
	}
}
