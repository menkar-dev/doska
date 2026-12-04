package main

import (
	"net/http"
	"sort"
	"strings"
)

// Реестр системных полей (DOSKA-93, docs/architecture-data-driven.md §4.2, §4.8). Одно поле описано
// одним дескриптором; из него при старте строятся списки, которые раньше велись параллельно:
// jqlFields, jqlFieldNames, jqlOrder, jqlOrderNames (jql.go), suggestFields и classOf
// (jql_suggest.go), listCols (list_sort.go), cmdWords (command.go). Добавить поле — значит добавить
// дескриптор сюда и вызвать rebuildFieldTables.

// fieldDesc описывает одно поле.
type fieldDesc struct {
	Key    string   // имя поля в сообщениях и подсказках (fixVersion); в API — key
	Names  []string // имена и синонимы в условии JQL, строчными; пусто — по полю не фильтруют
	Type   string   // enum, text, number, date, user, key, bool
	Class  fieldClass
	Filter jqlFieldFn // условие JQL; nil — по полю не фильтруют
	Hint   string     // подсказка в списке полей
	Values string     // источник значений для подсказок: status, project, label, assignee, sprint, version, type, category, epic, issue
	Sort   []string   // имена в ORDER BY, строчными
	Order  []jqlOrderTerm
	Col    *listCol  // столбец списка задач
	Cmd    []cmdWord // слова командного окна
	Pos    fieldPos
	System bool
}

// fieldPos — место поля в каждом из упорядоченных списков; 0 — в список не входит.
type fieldPos struct {
	Names   int // перечень в тексте ошибки и описании search_tasks
	Suggest int // подсказки полей
	Order   int // перечень сортировок
	Col     int // столбцы списка
}

// fieldRegistry — системные поля; заполняется в init, потому что условия ссылаются на функции,
// которые читают таблицы реестра (иначе — цикл инициализации).
var fieldRegistry []fieldDesc

// Таблицы, построенные из реестра.
var (
	fieldByName   map[string]*fieldDesc // по любому имени фильтра
	fieldBySort   map[string]*fieldDesc // по любому имени сортировки
	jqlFields     map[string]jqlFieldFn
	jqlFieldNames string
	jqlOrder      map[string][]jqlOrderTerm
	jqlOrderNames string
	suggestFields []struct{ name, hint string }
	listCols      []listCol
	cmdWords      []cmdWord
)

func init() {
	fieldRegistry = systemFields()
	rebuildFieldTables()
}

func ordNum(e string) []jqlOrderTerm  { return []jqlOrderTerm{{expr: e}} }
func ordText(e string) []jqlOrderTerm { return []jqlOrderTerm{{expr: e, text: true}} }
func ordNullsLast(e string) []jqlOrderTerm {
	return []jqlOrderTerm{{expr: e + " IS NULL", nullFlag: true}, {expr: e}}
}

func systemFields() []fieldDesc {
	fs := []fieldDesc{
		{Key: "project", Names: []string{"project"}, Type: "enum", Class: fcEnum, Filter: jqlProject, Hint: "Project", Values: "project",
			Sort: []string{"project"}, Order: ordText("COALESCE(t.project, '')"), Pos: fieldPos{Names: 1, Suggest: 1, Order: 12}},
		{Key: "status", Names: []string{"status"}, Type: "enum", Class: fcEnumNoEmpty, Filter: jqlStatus, Hint: "Workflow state", Values: "status",
			Sort: []string{"status"}, Order: ordNum("st.pos"), Pos: fieldPos{Names: 2, Suggest: 2, Order: 7, Col: 3},
			Col: &listCol{Key: "state", Label: "State", Order: "status"},
			Cmd: []cmdWord{{name: "state", field: "status", hint: "Move to a status", pos: 1}}},
		{Key: "category", Names: []string{"category", "statuscategory"}, Type: "enum", Class: fcEnumNoEmpty, Filter: jqlCategory, Hint: "State category", Values: "category",
			Sort: []string{"category"}, Order: ordText("st.category"), Pos: fieldPos{Names: 3, Suggest: 3, Order: 8}},
		{Key: "type", Names: []string{"type", "issuetype"}, Type: "enum", Class: fcEnumNoEmpty, Filter: jqlType, Hint: "Task, bug, story…", Values: "type",
			Sort: []string{"type"}, Order: ordText("t.type"), Pos: fieldPos{Names: 4, Suggest: 4, Order: 10},
			Cmd: []cmdWord{{name: "type", field: "type", hint: "Task, Bug, Story, Epic, Subtask", pos: 9}}},
		{Key: "label", Names: []string{"label", "labels", "tag"}, Type: "enum", Class: fcEnum, Filter: jqlLabel, Hint: "Label", Values: "label",
			Pos: fieldPos{Names: 5, Suggest: 5},
			Cmd: []cmdWord{
				{name: "tag", field: "add_labels", hint: "Add a label", free: true, pos: 7},
				{name: "untag", field: "remove_labels", hint: "Remove a label", free: true, pos: 8},
			}},
		{Key: "assignee", Names: []string{"assignee"}, Type: "user", Class: fcEnum, Filter: jqlAssignee, Hint: "Person", Values: "assignee",
			Sort: []string{"assignee"}, Order: ordText("t.assignee"), Pos: fieldPos{Names: 6, Suggest: 6, Order: 11, Col: 5},
			Col: &listCol{Key: "assignee", Label: "Assignee", Order: "assignee", Hide: true},
			Cmd: []cmdWord{
				{name: "for", field: "assignee", hint: "Assign to me or a name", free: true, pos: 2},
				{name: "assignee", field: "assignee", hint: "Assign to me, a name or none", free: true, pos: 3},
			}},
		{Key: "priority", Names: []string{"priority"}, Type: "enum", Class: fcPriority, Filter: jqlPriority, Hint: "P0 is highest",
			Sort: []string{"priority"}, Order: ordNum("t.priority"), Pos: fieldPos{Names: 7, Suggest: 7, Order: 2, Col: 4},
			Col: &listCol{Key: "priority", Label: "Priority", Order: "priority"},
			Cmd: []cmdWord{{name: "priority", field: "priority", hint: "P0–P3 or Critical, High, Normal, Low", pos: 4}}},
		{Key: "sprint", Names: []string{"sprint"}, Type: "enum", Class: fcEnum, Filter: jqlSprint, Hint: "Sprint", Values: "sprint",
			Pos: fieldPos{Names: 8, Suggest: 8},
			Cmd: []cmdWord{{name: "sprint", field: "sprint", hint: "current, next, backlog or a name", numeric: true, pos: 5}}},
		{Key: "fixVersion", Names: []string{"fixversion", "version", "release"}, Type: "enum", Class: fcEnum, Filter: jqlFixVersion, Hint: "Release", Values: "version",
			Pos: fieldPos{Names: 9, Suggest: 9},
			Cmd: []cmdWord{{name: "version", field: "fix_version", hint: "Release name or none", numeric: true, pos: 6}}},
		{Key: "text", Names: []string{"text"}, Type: "text", Class: fcText, Filter: jqlText("t.search"), Hint: "Title, description, comments",
			Pos: fieldPos{Names: 10, Suggest: 12}},
		{Key: "title", Names: []string{"title", "summary"}, Type: "text", Class: fcText, Filter: jqlText("ulower(t.title)"), Hint: "Title contains",
			Sort: []string{"title", "summary"}, Order: ordText("t.title"), Pos: fieldPos{Names: 11, Suggest: 13, Order: 13, Col: 2},
			Col: &listCol{Key: "summary", Label: "Summary", Order: "title", Fixed: true}},
		{Key: "description", Names: []string{"description"}, Type: "text", Class: fcText, Filter: jqlText("ulower(t.description)"), Hint: "Description contains",
			Pos: fieldPos{Names: 12, Suggest: 20}},
		{Key: "created", Names: []string{"created"}, Type: "date", Class: fcDate, Filter: jqlTime("t.created_at"), Hint: "Date",
			Sort: []string{"created"}, Order: ordNum("t.id"), Pos: fieldPos{Names: 13, Suggest: 14, Order: 3}},
		{Key: "updated", Names: []string{"updated"}, Type: "date", Class: fcDate, Filter: jqlTime("t.updated_at"), Hint: "Date",
			Sort: []string{"updated"}, Order: ordNum("t.updated_at"), Pos: fieldPos{Names: 14, Suggest: 15, Order: 4, Col: 7},
			Col: &listCol{Key: "updated", Label: "Updated", Order: "updated", Desc: true, Hide: true}},
		{Key: "resolved", Names: []string{"resolved"}, Type: "date", Class: fcDateEmpty, Filter: jqlTime("t.done_at"), Hint: "Date done",
			Sort: []string{"resolved"}, Order: ordNullsLast("t.done_at"), Pos: fieldPos{Names: 15, Suggest: 16, Order: 14}},
		{Key: "due", Names: []string{"due"}, Type: "date", Class: fcDateEmpty, Filter: jqlDue, Hint: "Date",
			Sort: []string{"due"}, Order: ordNullsLast("t.due"), Pos: fieldPos{Names: 16, Suggest: 17, Order: 6}},
		{Key: "start", Names: []string{"start", "startdate"}, Type: "date", Class: fcDateEmpty, Filter: jqlStart,
			Sort: []string{"start", "startdate"}, Order: ordNullsLast("t.start_date")},
		{Key: "key", Names: []string{"key", "id", "issue", "issuekey"}, Type: "key", Class: fcKey, Filter: jqlKey, Hint: "Issue key", Values: "issue",
			Sort: []string{"key", "id"}, Order: ordNum("t.id"), Pos: fieldPos{Names: 17, Suggest: 19, Order: 5, Col: 1},
			Col: &listCol{Key: "id", Label: "ID", Order: "key", Fixed: true}}, // j/k/x ходят по ссылкам ID
		{Key: "parent", Names: []string{"parent"}, Type: "key", Class: fcEnum, Filter: jqlParent, Hint: "Epic or parent issue", Values: "epic",
			Pos: fieldPos{Names: 18, Suggest: 10},
			Cmd: []cmdWord{{name: "parent", field: "parent", hint: "Parent task key", free: true, pos: 11}}},
		{Key: "estimate", Names: []string{"estimate", "points", "storypoints"}, Type: "number", Class: fcNumber, Filter: jqlPoints, Hint: "Story points",
			Sort: []string{"estimate", "points"}, Order: ordNullsLast("t.points"), Pos: fieldPos{Names: 19, Suggest: 18, Order: 9, Col: 6},
			Col: &listCol{Key: "sp", Label: "SP", Order: "estimate", Num: true, Hide: true},
			Cmd: []cmdWord{{name: "estimate", field: "estimate", hint: "Story points: 1, 2, 3, 5, 8, 13", pos: 10}}},
		{Key: "blocked", Names: []string{"blocked"}, Type: "bool", Class: fcBool, Filter: jqlBlocked, Hint: "Has open blockers",
			Pos: fieldPos{Names: 20, Suggest: 11}},
		// Только сортировка: порядок ранга доски.
		{Key: "rank", Type: "number", Sort: []string{"rank"}, Order: ordNum("t.rank"), Pos: fieldPos{Order: 1}},
	}
	for i := range fs {
		fs[i].System = true
	}
	return fs
}

// rebuildFieldTables пересобирает таблицы из fieldRegistry. Вызывается при старте и тестом после того,
// как он добавил или убрал дескриптор.
func rebuildFieldTables() {
	fieldByName = map[string]*fieldDesc{}
	fieldBySort = map[string]*fieldDesc{}
	jqlFields = map[string]jqlFieldFn{}
	jqlOrder = map[string][]jqlOrderTerm{}
	suggestFields = nil
	listCols = nil
	cmdWords = nil
	for i := range fieldRegistry {
		f := &fieldRegistry[i]
		for _, n := range f.Names {
			fieldByName[n] = f
			if f.Filter != nil {
				jqlFields[n] = f.Filter
			}
		}
		for _, n := range f.Sort {
			fieldBySort[n] = f
			jqlOrder[n] = f.Order
		}
	}
	by := func(pick func(fieldPos) int) []*fieldDesc {
		var out []*fieldDesc
		for i := range fieldRegistry {
			if pick(fieldRegistry[i].Pos) > 0 {
				out = append(out, &fieldRegistry[i])
			}
		}
		sort.SliceStable(out, func(a, b int) bool { return pick(out[a].Pos) < pick(out[b].Pos) })
		return out
	}
	var names []string
	for _, f := range by(func(p fieldPos) int { return p.Names }) {
		names = append(names, f.Key)
	}
	jqlFieldNames = strings.Join(names, ", ")
	for _, f := range by(func(p fieldPos) int { return p.Suggest }) {
		suggestFields = append(suggestFields, struct{ name, hint string }{f.Key, f.Hint})
	}
	names = nil
	for _, f := range by(func(p fieldPos) int { return p.Order }) {
		names = append(names, f.Sort[0])
	}
	jqlOrderNames = strings.Join(names, ", ")
	for _, f := range by(func(p fieldPos) int { return p.Col }) {
		listCols = append(listCols, *f.Col)
	}
	var cw []cmdWord
	for i := range fieldRegistry {
		cw = append(cw, fieldRegistry[i].Cmd...)
	}
	sort.SliceStable(cw, func(a, b int) bool { return cw[a].pos < cw[b].pos })
	cmdWords = cw
}

// classOf — класс операторов поля по любому его имени в JQL; для незнакомого — fcUnknown.
func classOf(field string) fieldClass {
	if f := fieldByName[field]; f != nil {
		return f.Class
	}
	return fcUnknown
}

// valuesOf — источник значений подсказок поля («» — нет).
func valuesOf(field string) string {
	if f := fieldByName[field]; f != nil {
		return f.Values
	}
	return ""
}

// orderAlias — псевдонимы полей сортировки к одному имени: первое имя дескриптора.
func orderAlias(f string) string {
	f = strings.ToLower(f)
	if d := fieldBySort[f]; d != nil {
		return d.Sort[0]
	}
	return f
}

// ---------- GET /api/fields ----------

// apiField — поле для /api/fields. JQL — имя поля в JQL (fixVersion, label), а не имя в REST (fix_version, tags);
// тип наружу не отдаётся, пока словарь типов не сведён с §4.2 (кастомные поля, DOSKA-95). Ответ предварительный.
type apiField struct {
	JQL     string   `json:"jql"`
	Names   []string `json:"names"`
	Type    string   `json:"-"`
	System  bool     `json:"system"`
	Filter  bool     `json:"filter"`
	Sort    []string `json:"sort,omitempty"`
	Values  string   `json:"values,omitempty"`
	Hint    string   `json:"hint,omitempty"`
	Column  string   `json:"column,omitempty"`
	Command []string `json:"command,omitempty"`
}

// GET /api/fields — реестр полей (пока только системные), в порядке объявления в реестре.
// preliminary: форма изменится с кастомными полями (DOSKA-95).
func (a *app) apiFields(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"fields": registryJSON(), "preliminary": true})
}

func registryJSON() []apiField {
	out := make([]apiField, 0, len(fieldRegistry))
	for i := range fieldRegistry {
		f := &fieldRegistry[i]
		af := apiField{JQL: f.Key, Names: f.Names, Type: f.Type, System: f.System, Filter: f.Filter != nil,
			Sort: f.Sort, Values: f.Values, Hint: f.Hint}
		if af.Names == nil {
			af.Names = []string{}
		}
		if f.Col != nil {
			af.Column = f.Col.Key
		}
		for _, c := range f.Cmd {
			af.Command = append(af.Command, c.name)
		}
		out = append(out, af)
	}
	return out
}
