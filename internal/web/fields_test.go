package web

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/jql"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

// Перечни, собранные из реестра, совпадают с прежними рукописными: они попадают в тексты
// ошибок и в описание search_tasks.
func TestFieldRegistryGeneratedLists(t *testing.T) {
	if want := "project, status, category, type, label, assignee, priority, sprint, fixVersion, text, title, " +
		"description, created, updated, resolved, due, key, parent, estimate, blocked, dor, dod, sprintCount"; jql.JqlFieldNames != want {
		t.Errorf("поля: %q", jql.JqlFieldNames)
	}
	if want := "rank, priority, created, updated, key, due, status, category, estimate, type, assignee, project, title, resolved"; jql.JqlOrderNames != want {
		t.Errorf("сортировки: %q", jql.JqlOrderNames)
	}
	var cols, words, sug []string
	for _, c := range jql.ListCols {
		cols = append(cols, c.Key)
	}
	for _, w := range jql.CmdWords {
		words = append(words, w.Name)
	}
	for _, f := range jql.SuggestFields {
		sug = append(sug, f.Name)
	}
	if got := strings.Join(cols, " "); got != "id summary state priority assignee sp updated" {
		t.Errorf("столбцы: %s", got)
	}
	if got := strings.Join(words, " "); got != "state for assignee priority sprint version tag untag type estimate parent" {
		t.Errorf("слова: %s", got)
	}
	if got := strings.Join(sug, " "); got != "project status category type label assignee priority sprint fixVersion parent blocked text title created updated resolved due estimate key description dor dod sprintCount" {
		t.Errorf("подсказки: %s", got)
	}
	if len(jql.JqlFields) != 37 || len(jql.JqlOrder) != 19 {
		t.Errorf("имён: фильтр %d, сортировка %d", len(jql.JqlFields), len(jql.JqlOrder))
	}
}

// Новое поле — один дескриптор: его видят разбор JQL, ORDER BY, подсказки, столбцы списка и команды.
func TestFieldRegistryFakeDescriptor(t *testing.T) {
	saved := jql.FieldRegistry
	t.Cleanup(func() { jql.FieldRegistry = saved; jql.RebuildFieldTables() })
	jql.FieldRegistry = append(append([]jql.FieldDesc{}, saved...), jql.FieldDesc{
		Key: "zork", Names: []string{"zork", "zk"}, Type: "number", Class: jql.FcNumber, Hint: "Fake field",
		Filter: jql.JqlPoints, Sort: []string{"zork"}, Order: jql.OrdNum("t.points"),
		Col: &jql.ListCol{Key: "zk", Label: "Zork", Order: "zork"},
		Cmd: []jql.CmdWord{{Name: "zorkify", Field: "estimate", Hint: "Fake word", Pos: 99}},
		Pos: jql.FieldPos{Names: 50, Suggest: 50, Order: 50, Col: 50},
	})
	jql.RebuildFieldTables()

	s, _ := jqlStore(t)
	q, err := jql.CompileJQL(context.Background(), s.DB, s.Dialect, "zk >= 3 ORDER BY zork DESC", time.Now())
	if err != nil {
		t.Fatalf("разбор: %v", err)
	}
	if !strings.Contains(q.Where, "t.points") || !strings.Contains(q.Order, "t.points") {
		t.Errorf("SQL: where %q order %q", q.Where, q.Order)
	}
	if _, err := jql.CompileJQL(context.Background(), s.DB, s.Dialect, "nosuch = 1", time.Now()); err == nil || !strings.Contains(err.Error(), "sprintCount, zork") {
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
	if jql.ListCols[len(jql.ListCols)-1].Key != "zk" {
		t.Errorf("столбец: %+v", jql.ListCols)
	}
	if w := jql.CmdWordOf("zorkify"); w == nil || w.Field != "estimate" {
		t.Errorf("слово команды: %+v", w)
	}
	if r := cs(t, s, "|"); find(r, "zorkify") == nil {
		t.Errorf("слово в подсказках команды: %v", texts(r))
	}
}

func TestAPIFields(t *testing.T) {
	srv := newTestServer(t)
	var out struct {
		Fields []jql.ApiField `json:"items"`
	}
	if err := json.Unmarshal(call(t, srv, "GET", "/api/fields", nil, 200), &out); err != nil {
		t.Fatal(err)
	}
	by := map[string]jql.ApiField{}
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

// (D10, D11): параметры пакетной правки, поля её панели и приведение типов REST —
// из реестра. Сверка с прежними рукописными перечнями: поведение не изменилось.
func TestBulkAndRestFromRegistryMatchLegacyLists(t *testing.T) {
	var names, panel []string
	for _, b := range jql.BulkParams {
		names = append(names, b.Name)
	}
	for _, f := range jql.BulkPanelFields() {
		panel = append(panel, f.Name)
	}
	if got, want := strings.Join(names, " "), "assignee priority sprint fix_version type estimate parent add_labels remove_labels"; got != want {
		t.Errorf("параметры пакетной правки: %s", got)
	}
	if got, want := strings.Join(panel, " "), "assignee priority sprint fix_version add_labels remove_labels"; got != want {
		t.Errorf("поля панели: %s", got)
	}
	if got, want := jql.BulkNothingMsg(), "nothing to change: specify status/category, assignee, priority, sprint, fix_version, type, estimate, parent, add_labels or remove_labels"; got != want {
		t.Errorf("текст отказа:\n%s", got)
	}
	want := map[string]jql.RestKind{"priority": jql.RestString, "fix_version": jql.RestString, "sprint": jql.RestString,
		"estimate": jql.RestNumber, "value": jql.RestNumber, "estimate_hours": jql.RestNumber, "parent": jql.RestRef, "remaining_hours": jql.RestHours}
	if len(jql.RestFields) != len(want) {
		t.Errorf("приведение типов: %v", jql.RestFields)
	}
	for k, v := range want {
		if jql.RestFields[k] != v {
			t.Errorf("приведение %s: %v, ждали %v", k, jql.RestFields[k], v)
		}
	}
	for _, f := range jql.RegistryJSON() {
		if f.JQL == "value" || f.JQL == "estimate_hours" || f.JQL == "remaining_hours" {
			t.Errorf("служебное поле %s попало в /api/fields", f.JQL)
		}
	}
}

// Поле, отмеченное как правимое пакетно и с приведением типа, видят проверка пакетной правки,
// панель и разбор тела REST.
func TestBulkAndRestFakeDescriptor(t *testing.T) {
	saved := jql.FieldRegistry
	t.Cleanup(func() { jql.FieldRegistry = saved; jql.RebuildFieldTables() })
	jql.FieldRegistry = append(append([]jql.FieldDesc{}, saved...), jql.FieldDesc{
		Key: "zork", Type: "number", Internal: true,
		Bulk: []jql.BulkParam{{Name: "zork_n", Pos: 99, Panel: &jql.BulkPanel{Size: 5, Ph: "bulk.sprint", Aria: "bulk.sprint_aria", What: "bf_sprint"}}},
		Rest: []jql.RestField{{Name: "zork_n", Kind: jql.RestString}, {Name: "zork_s", Kind: jql.RestNumber}},
	})
	jql.RebuildFieldTables()

	if msg := jql.BulkNothingMsg(); !strings.HasSuffix(msg, "remove_labels or zork_n") {
		t.Errorf("отказ пакетной правки не знает поля: %s", msg)
	}
	s, _ := jqlStore(t)
	if _, err := s.BulkEdit(t.Context(), store.BulkInput{IDs: []int64{1}, Author: "claude-a"}); err == nil || !strings.Contains(err.Error(), "or zork_n") {
		t.Errorf("BulkEdit без изменений: %v", err)
	}
	if p := jql.BulkPanelFields(); p[len(p)-1].Name != "zork_n" {
		t.Errorf("панель: %+v", p)
	}
	raw := map[string]json.RawMessage{"zork_n": json.RawMessage("7"), "zork_s": json.RawMessage(`" 5 "`)}
	jql.CoerceREST(raw, jql.RestPatch)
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
		"api.go":            {`"fix_version", "sprint"`, `"estimate", "value"`},
		"../store/store.go": {`"fix_version", "sprint"`, `"estimate", "value"`, `raw["remaining_hours"]`, "specify status/category, assignee"},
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

// bulkPanelMissingKeys — ключи панели пакетной правки (js.app.<What>, Ph, Aria,
// Hint), которых нет в каталоге.
func bulkPanelMissingKeys(cat map[string]string) []string {
	var miss []string
	for _, f := range jql.BulkPanelFields() {
		keys := []string{f.Ph, f.Aria}
		if f.What != "" {
			keys = append(keys, "js.app."+f.What)
		}
		if f.Hint != "" {
			keys = append(keys, f.Hint)
		}
		for _, k := range keys {
			if _, ok := cat[k]; !ok {
				miss = append(miss, k)
			}
		}
	}
	return miss
}

func TestBulkPanelI18nKeys(t *testing.T) {
	for _, f := range jql.BulkPanelFields() {
		if f.What == "" && f.Sign == "" {
			t.Errorf("поле панели %s: не задан ни What, ни Sign", f.Name)
		}
	}
	for _, l := range i18n.Langs {
		if miss := bulkPanelMissingKeys(i18n.Catalogs[l]); len(miss) > 0 {
			t.Errorf("%s: в каталоге нет ключей панели: %v", l, miss)
		}
	}
	// Сторож действительно ловит пропажу ключа.
	cp := map[string]string{}
	for k, v := range i18n.Catalogs[i18n.LangEN] {
		cp[k] = v
	}
	delete(cp, "bulk.release_aria")
	if miss := bulkPanelMissingKeys(cp); len(miss) != 1 || miss[0] != "bulk.release_aria" {
		t.Errorf("сторож не заметил удалённый ключ: %v", miss)
	}
}

// coerceREST: приведение значений тела в обоих режимах.
func TestCoerceRESTTable(t *testing.T) {
	type tc struct {
		name, key, in string // in пусто — поля нет в теле
		mode          jql.RestMode
		want          string // "" — ключ удалён из тела
		parent        string // ожидаемый parent ("<nil>" — не вынут)
	}
	for _, c := range []tc{
		{"нет поля", "priority", "", jql.RestPatch, "", "<nil>"},
		{"priority числом", "priority", `1`, jql.RestCreate, `"1"`, "<nil>"},
		{"priority null", "priority", `null`, jql.RestPatch, `null`, "<nil>"},
		{"priority строкой", "sprint", `"x"`, jql.RestPatch, `"x"`, "<nil>"},
		{"estimate строкой, create", "estimate", `" #5 "`, jql.RestCreate, `5`, "<nil>"},
		{"estimate пусто, create", "estimate", `""`, jql.RestCreate, "", "<nil>"},
		{"estimate пусто, patch", "estimate", `" "`, jql.RestPatch, `0`, "<nil>"},
		{"estimate строкой, patch", "value", `"3"`, jql.RestPatch, `3`, "<nil>"},
		{"estimate null", "estimate", `null`, jql.RestPatch, `null`, "<nil>"},
		{"estimate неверный тип", "estimate", `"abc"`, jql.RestPatch, `abc`, "<nil>"},
		{"remaining пусто, patch", "remaining_hours", `""`, jql.RestPatch, `-1`, "<nil>"},
		{"remaining запятая, patch", "remaining_hours", `"1,5"`, jql.RestPatch, `1.5`, "<nil>"},
		{"remaining, create не трогает", "remaining_hours", `"1,5"`, jql.RestCreate, `"1,5"`, "<nil>"},
		{"parent ключ, create", "parent", `"TSK-12"`, jql.RestCreate, "", "TSK-12"},
		{"parent номер строкой, create", "parent", `"#12"`, jql.RestCreate, `12`, "<nil>"},
		{"parent пусто, create", "parent", `""`, jql.RestCreate, "", "<nil>"},
		{"parent null, patch", "parent", `null`, jql.RestPatch, "", ""},
		{"parent none, patch", "parent", `"none"`, jql.RestPatch, "", ""},
		{"parent 0, patch", "parent", `0`, jql.RestPatch, "", ""},
		{"parent ключ, patch", "parent", `"#TSK-3"`, jql.RestPatch, "", "TSK-3"},
	} {
		raw := map[string]json.RawMessage{}
		if c.in != "" {
			raw[c.key] = json.RawMessage(c.in)
		}
		p := jql.CoerceREST(raw, c.mode)
		got := "<nil>"
		if p != nil {
			got = *p
		}
		if got != c.parent {
			t.Errorf("%s: parent %q, ждали %q", c.name, got, c.parent)
		}
		if c.in != "" && string(raw[c.key]) != c.want {
			t.Errorf("%s: значение %q, ждали %q", c.name, raw[c.key], c.want)
		}
	}
}
