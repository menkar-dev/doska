package main

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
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
	Col    *listCol    // столбец списка задач
	Cmd    []cmdWord   // слова командного окна
	Bulk   []bulkParam // параметры пакетной правки (POST /api/tasks/bulk)
	Rest   []restField // приведение типов в теле REST (DOSKA-143)
	Pos    fieldPos
	System bool
	// Internal — служебный дескриптор: только приведение типов REST, наружу (/api/fields) не отдаётся.
	Internal bool
}

// bulkParam — параметр пакетной правки: имя ключа в теле запроса, место в перечне и, если есть, поле панели
// «Fields» над списком и бэклогом. Panel == nil — параметр есть в API, а панели у него нет.
type bulkParam struct {
	Name  string
	Pos   int
	Panel *bulkPanel
}

// bulkPanel — как параметр рисуется в панели пакетной правки. Тексты — ключи словаря интерфейса.
type bulkPanel struct {
	Select []string // непусто — выпадающий список с этими значениями; пусто — строка ввода
	Size   int      // ширина строки ввода
	List   string   // id datalist подсказок
	Ph     string   // подпись (placeholder или первый пункт списка)
	Aria   string   // aria-label
	Hint   string   // title; пусто — без подсказки
	What   string   // ключ скрипта: «что меняем» в подтверждении; пусто — список через запятую
	Sign   string   // знак перед списком в подтверждении (для What == "")
	Clear  bool     // «-» или «—» означает снять значение
}

// restKind — как приводится значение поля в теле REST.
type restKind int

const (
	restString restKind = iota + 1 // число принимается как строка: priority, fix_version, sprint
	restNumber                     // строка принимается как число: estimate, value, estimate_hours
	restRef                        // номер или ключ задачи: parent
	restHours                      // часы с запятой; пусто — снять (-1): remaining_hours
)

// restField — имя ключа тела REST и вид приведения.
type restField struct {
	Name string
	Kind restKind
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
	bulkParams    []bulkParam         // параметры пакетной правки по порядку
	restFields    map[string]restKind // имя ключа тела REST -> вид приведения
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
			Sort: []string{"type"}, Order: ordText("t.type"), Bulk: []bulkParam{{Name: "type", Pos: 5}}, Pos: fieldPos{Names: 4, Suggest: 4, Order: 10},
			Cmd: []cmdWord{{name: "type", field: "type", hint: "Task, Bug, Story, Epic, Subtask", pos: 9}}},
		{Key: "label", Names: []string{"label", "labels", "tag"}, Type: "enum", Class: fcEnum, Filter: jqlLabel, Hint: "Label", Values: "label",
			Bulk: []bulkParam{
				{Name: "add_labels", Pos: 8, Panel: &bulkPanel{Size: 12, List: "bulk-labels", Ph: "bulk.add_labels", Aria: "bulk.add_labels_aria", Sign: "+"}},
				{Name: "remove_labels", Pos: 9, Panel: &bulkPanel{Size: 12, List: "bulk-labels", Ph: "bulk.remove_labels", Aria: "bulk.remove_labels_aria", Sign: "\u2212"}},
			},
			Pos: fieldPos{Names: 5, Suggest: 5},
			Cmd: []cmdWord{
				{name: "tag", field: "add_labels", hint: "Add a label", free: true, pos: 7},
				{name: "untag", field: "remove_labels", hint: "Remove a label", free: true, pos: 8},
			}},
		{Key: "assignee", Names: []string{"assignee"}, Type: "user", Class: fcEnum, Filter: jqlAssignee, Hint: "Person", Values: "assignee",
			Sort: []string{"assignee"}, Order: ordText("t.assignee"),
			Bulk: []bulkParam{{Name: "assignee", Pos: 1, Panel: &bulkPanel{Size: 12, Ph: "bulk.assignee", Aria: "bulk.assignee_aria", Hint: "bulk.assignee_hint", What: "bf_assignee", Clear: true}}},
			Pos:  fieldPos{Names: 6, Suggest: 6, Order: 11, Col: 5},
			Col:  &listCol{Key: "assignee", Label: "Assignee", Order: "assignee", Hide: true},
			Cmd: []cmdWord{
				{name: "for", field: "assignee", hint: "Assign to me or a name", free: true, pos: 2},
				{name: "assignee", field: "assignee", hint: "Assign to me, a name or none", free: true, pos: 3},
			}},
		{Key: "priority", Names: []string{"priority"}, Type: "enum", Class: fcPriority, Filter: jqlPriority, Hint: "P0 is highest",
			Sort: []string{"priority"}, Order: ordNum("t.priority"),
			Bulk: []bulkParam{{Name: "priority", Pos: 2, Panel: &bulkPanel{Select: []string{"P0", "P1", "P2", "P3"}, Ph: "bulk.priority", Aria: "bulk.priority_aria", What: "bf_priority"}}},
			Rest: []restField{{"priority", restString}}, Pos: fieldPos{Names: 7, Suggest: 7, Order: 2, Col: 4},
			Col: &listCol{Key: "priority", Label: "Priority", Order: "priority"},
			Cmd: []cmdWord{{name: "priority", field: "priority", hint: "P0–P3 or Critical, High, Normal, Low", pos: 4}}},
		{Key: "sprint", Names: []string{"sprint"}, Type: "enum", Class: fcEnum, Filter: jqlSprint, Hint: "Sprint", Values: "sprint",
			Bulk: []bulkParam{{Name: "sprint", Pos: 3, Panel: &bulkPanel{Size: 14, Ph: "bulk.sprint", Aria: "bulk.sprint_aria", Hint: "bulk.sprint_hint", What: "bf_sprint"}}},
			Rest: []restField{{"sprint", restString}},
			Pos:  fieldPos{Names: 8, Suggest: 8},
			Cmd:  []cmdWord{{name: "sprint", field: "sprint", hint: "current, next, backlog or a name", numeric: true, pos: 5}}},
		{Key: "fixVersion", Names: []string{"fixversion", "version", "release"}, Type: "enum", Class: fcEnum, Filter: jqlFixVersion, Hint: "Release", Values: "version",
			Bulk: []bulkParam{{Name: "fix_version", Pos: 4, Panel: &bulkPanel{Size: 10, Ph: "bulk.release", Aria: "bulk.release_aria", Hint: "bulk.release_hint", What: "bf_release"}}},
			Rest: []restField{{"fix_version", restString}},
			Pos:  fieldPos{Names: 9, Suggest: 9},
			Cmd:  []cmdWord{{name: "version", field: "fix_version", hint: "Release name or none", numeric: true, pos: 6}}},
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
			Bulk: []bulkParam{{Name: "parent", Pos: 7}}, Rest: []restField{{"parent", restRef}},
			Pos: fieldPos{Names: 18, Suggest: 10},
			Cmd: []cmdWord{{name: "parent", field: "parent", hint: "Parent task key", free: true, pos: 11}}},
		{Key: "estimate", Names: []string{"estimate", "points", "storypoints"}, Type: "number", Class: fcNumber, Filter: jqlPoints, Hint: "Story points",
			Sort: []string{"estimate", "points"}, Order: ordNullsLast("t.points"),
			Bulk: []bulkParam{{Name: "estimate", Pos: 6}}, Rest: []restField{{"estimate", restNumber}}, Pos: fieldPos{Names: 19, Suggest: 18, Order: 9, Col: 6},
			Col: &listCol{Key: "sp", Label: "SP", Order: "estimate", Num: true, Hide: true},
			Cmd: []cmdWord{{name: "estimate", field: "estimate", hint: "Story points: 1, 2, 3, 5, 8, 13", pos: 10}}},
		{Key: "blocked", Names: []string{"blocked"}, Type: "bool", Class: fcBool, Filter: jqlBlocked, Hint: "Has open blockers",
			Pos: fieldPos{Names: 20, Suggest: 11}},
		{Key: "dor", Names: []string{"dor"}, Type: "enum", Class: fcEnum, Filter: jqlChecklist(fieldDoR), Hint: "Ready checklist: met, unmet", Values: "checklist",
			Pos: fieldPos{Names: 21, Suggest: 21}},
		{Key: "dod", Names: []string{"dod"}, Type: "enum", Class: fcEnum, Filter: jqlChecklist(fieldDoD), Hint: "Done checklist: met, unmet", Values: "checklist",
			Pos: fieldPos{Names: 22, Suggest: 22}},
		// Только приведение типов REST: поля задачи, которых нет ни в JQL, ни в списках.
		{Key: "value", Type: "number", Internal: true, Rest: []restField{{"value", restNumber}}},
		{Key: "estimate_hours", Type: "number", Internal: true, Rest: []restField{{"estimate_hours", restNumber}}},
		{Key: "remaining_hours", Type: "number", Internal: true, Rest: []restField{{"remaining_hours", restHours}}},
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
	bulkParams = nil
	restFields = map[string]restKind{}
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
	for i := range fieldRegistry {
		bulkParams = append(bulkParams, fieldRegistry[i].Bulk...)
		for _, r := range fieldRegistry[i].Rest {
			restFields[r.Name] = r.Kind
		}
	}
	sort.SliceStable(bulkParams, func(a, b int) bool { return bulkParams[a].Pos < bulkParams[b].Pos })
}

// bulkNothingMsg — текст отказа пакетной правки, когда не задано ни одного изменения. Перечень параметров — из реестра.
func bulkNothingMsg() string {
	names := []string{"status/category"}
	for _, b := range bulkParams {
		names = append(names, b.Name)
	}
	n := len(names)
	return "nothing to change: specify " + strings.Join(names[:n-1], ", ") + " or " + names[n-1]
}

// bulkPanelField — поле панели пакетной правки для шаблона.
type bulkPanelField struct {
	Name string
	bulkPanel
}

// bulkPanelFields — поля панели «Fields» в порядке параметров; параметры без панели пропускаются.
func bulkPanelFields() []bulkPanelField {
	var out []bulkPanelField
	for _, b := range bulkParams {
		if b.Panel != nil {
			out = append(out, bulkPanelField{Name: b.Name, bulkPanel: *b.Panel})
		}
	}
	return out
}

// restMode — чем приведение для создания задачи отличается от приведения для PATCH.
type restMode int

const (
	restCreate restMode = iota // POST /api/tasks: пустое число — поле не задано, «#» в начале срезается
	restPatch                  // PATCH /api/tasks/{id}: пустое число — 0 (снять), parent разбирается отдельно
)

// coerceREST приводит значения тела запроса по реестру: число вместо строки и наоборот, как присылают формы
// и curl. Возвращает parent, вынутый из тела, — ссылкой (create: ключ TSK-12 для разрешения позже;
// patch: номер или ключ, "" — снять); nil — parent не присылали.
func coerceREST(raw map[string]json.RawMessage, mode restMode) *string {
	var parent *string
	for k, kind := range restFields {
		v, ok := raw[k]
		if !ok {
			continue
		}
		switch kind {
		case restString:
			if len(v) > 0 && v[0] != '"' && string(v) != "null" {
				raw[k] = json.RawMessage(strconv.Quote(string(v)))
			}
		case restNumber:
			if len(v) > 1 && v[0] == '"' {
				var str string
				json.Unmarshal(v, &str)
				if mode == restCreate {
					str = strings.TrimPrefix(strings.TrimSpace(str), "#")
					if str == "" {
						delete(raw, k)
						continue
					}
				} else if strings.TrimSpace(str) == "" {
					str = "0"
				}
				raw[k] = json.RawMessage(strings.TrimSpace(str))
			}
		case restHours:
			if mode == restPatch && len(v) > 1 && v[0] == '"' {
				var str string
				json.Unmarshal(v, &str)
				if str = strings.TrimSpace(strings.ReplaceAll(str, ",", ".")); str == "" {
					str = "-1" // снять явный остаток
				}
				raw[k] = json.RawMessage(str)
			}
		case restRef:
			if mode == restCreate {
				if len(v) > 1 && v[0] == '"' {
					var str string
					json.Unmarshal(v, &str)
					str = strings.TrimPrefix(strings.TrimSpace(str), "#")
					if str == "" {
						delete(raw, k)
						continue
					}
					if _, err := strconv.ParseInt(str, 10, 64); err != nil {
						parent = &str
						delete(raw, k)
						continue
					}
					raw[k] = json.RawMessage(str)
				}
				continue
			}
			// patch: номер или ключ родителя; 0, "", "none" или null — снять.
			var str string
			switch {
			case string(v) == "null":
			case len(v) > 0 && v[0] == '"':
				json.Unmarshal(v, &str)
			default:
				str = string(v)
			}
			str = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(str), "#"))
			if str == "0" || strings.EqualFold(str, "none") {
				str = ""
			}
			parent = &str
			delete(raw, k)
		}
	}
	return parent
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
		if f.Internal {
			continue
		}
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
