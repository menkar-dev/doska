package jql

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
)

// Реестр системных полей. Добавить поле — значит добавить дескриптор сюда и вызвать
// rebuildFieldTables.

// FieldType — вид значения поля; согласован с Class (TestFieldTypeMatchesClass).
type FieldType string

const (
	FieldEnum   FieldType = "enum"
	FieldText   FieldType = "text"
	FieldNumber FieldType = "number"
	FieldDate   FieldType = "date"
	FieldUser   FieldType = "user"
	FieldKey    FieldType = "key"
	FieldBool   FieldType = "bool"
)

// FieldDesc описывает одно поле.
type FieldDesc struct {
	Key    string   // имя поля в сообщениях и подсказках (fixVersion); в API — key
	Names  []string // имена и синонимы в условии JQL, строчными; пусто — по полю не фильтруют
	Type   FieldType
	Class  fieldClass
	Filter jqlFieldFn // условие JQL; nil — по полю не фильтруют
	Hint   string     // подсказка в списке полей
	Values string     // источник значений для подсказок: status, project, label, assignee, sprint, version, type, category, epic, issue
	Sort   []string   // имена в ORDER BY, строчными
	Order  []jqlOrderTerm
	Col    *ListCol    // столбец списка задач
	Cmd    []CmdWord   // слова командного окна
	Bulk   []BulkParam // параметры пакетной правки (POST /api/tasks/bulk)
	Rest   []RestField // приведение типов в теле REST
	Pos    FieldPos
	System bool
	// Internal — служебный дескриптор: только приведение типов REST, наружу (/api/fields) не отдаётся.
	Internal bool
}

// BulkParam — параметр пакетной правки: имя ключа в теле запроса, место в перечне
// и, если есть, поле панели «Fields» над списком и бэклогом.
type BulkParam struct {
	Name  string
	Pos   int
	Panel *BulkPanel
}

// BulkPanel — как параметр рисуется в панели пакетной правки. Тексты — ключи словаря интерфейса.
type BulkPanel struct {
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

// RestKind — как приводится значение поля в теле REST.
type RestKind int

const (
	RestString RestKind = iota + 1 // число принимается как строка: priority, fix_version, sprint
	RestNumber                     // строка принимается как число: estimate, value, estimate_hours
	RestRef                        // номер или ключ задачи: parent
	RestHours                      // часы с запятой; пусто — снять (-1): remaining_hours
)

// RestField — имя ключа тела REST и вид приведения.
type RestField struct {
	Name string
	Kind RestKind
}

// FieldPos — место поля в каждом из упорядоченных списков; 0 — в список не входит.
type FieldPos struct {
	Names   int // перечень в тексте ошибки и описании search_tasks
	Suggest int // подсказки полей
	Order   int // перечень сортировок
	Col     int // столбцы списка
}

// FieldRegistry — системные поля; заполняется в init, потому что условия ссылаются на функции,
// которые читают таблицы реестра (иначе — цикл инициализации).
var FieldRegistry []FieldDesc

// Таблицы, построенные из реестра.
var (
	fieldByName   map[string]*FieldDesc // по любому имени фильтра
	fieldBySort   map[string]*FieldDesc // по любому имени сортировки
	JqlFields     map[string]jqlFieldFn
	JqlFieldNames string
	JqlOrder      map[string][]jqlOrderTerm
	JqlOrderNames string
	SuggestFields []struct{ Name, hint string }
	ListCols      []ListCol
	CmdWords      []CmdWord
	BulkParams    []BulkParam         // параметры пакетной правки по порядку
	RestFields    map[string]RestKind // имя ключа тела REST -> вид приведения
)

func init() {
	store.CoercePatch = func(raw map[string]json.RawMessage) *string { return CoerceREST(raw, RestPatch) }
	store.BulkNothing = bulkNothingErr
	FieldRegistry = systemFields()
	RebuildFieldTables()
}

func OrdNum(e string) []jqlOrderTerm { return []jqlOrderTerm{{expr: e}} }

func ordText(e string) []jqlOrderTerm { return []jqlOrderTerm{{expr: e, text: true}} }

func ordNullsLast(e string) []jqlOrderTerm {
	return []jqlOrderTerm{{expr: e + " IS NULL", nullFlag: true}, {expr: e}}
}

func systemFields() []FieldDesc {
	fs := []FieldDesc{
		{Key: "project", Names: []string{"project"}, Type: FieldEnum, Class: fcEnum, Filter: jqlProject, Hint: "Project", Values: "project",
			Sort: []string{"project"}, Order: ordText("COALESCE(t.project, '')"), Pos: FieldPos{Names: 1, Suggest: 1, Order: 12}},
		{Key: "status", Names: []string{"status"}, Type: FieldEnum, Class: fcEnumNoEmpty, Filter: jqlStatus, Hint: "Workflow state", Values: "status",
			Sort: []string{"status"}, Order: OrdNum("st.pos"), Pos: FieldPos{Names: 2, Suggest: 2, Order: 7, Col: 3},
			Col: &ListCol{Key: "state", Label: "State", Order: "status"},
			Cmd: []CmdWord{{Name: "state", Field: "status", Hint: "Move to a status", Pos: 1}}},
		{Key: "category", Names: []string{"category", "statuscategory"}, Type: FieldEnum, Class: fcEnumNoEmpty, Filter: jqlCategory, Hint: "State category", Values: "category",
			Sort: []string{"category"}, Order: ordText("st.category"), Pos: FieldPos{Names: 3, Suggest: 3, Order: 8}},
		{Key: "type", Names: []string{"type", "issuetype"}, Type: FieldEnum, Class: fcEnumNoEmpty, Filter: jqlType, Hint: "Task, bug, story…", Values: "type",
			Sort: []string{"type"}, Order: ordText("t.type"), Bulk: []BulkParam{{Name: "type", Pos: 5}}, Pos: FieldPos{Names: 4, Suggest: 4, Order: 10},
			Cmd: []CmdWord{{Name: "type", Field: "type", Hint: "Task, Bug, Story, Epic, Subtask", Pos: 9}}},
		{Key: "label", Names: []string{"label", "labels", "tag"}, Type: FieldEnum, Class: fcEnum, Filter: jqlLabel, Hint: "Label", Values: "label",
			Bulk: []BulkParam{
				{Name: "add_labels", Pos: 8, Panel: &BulkPanel{Size: 12, List: "bulk-labels", Ph: "bulk.add_labels", Aria: "bulk.add_labels_aria", Sign: "+"}},
				{Name: "remove_labels", Pos: 9, Panel: &BulkPanel{Size: 12, List: "bulk-labels", Ph: "bulk.remove_labels", Aria: "bulk.remove_labels_aria", Sign: "\u2212"}},
			},
			Pos: FieldPos{Names: 5, Suggest: 5},
			Cmd: []CmdWord{
				{Name: "tag", Field: "add_labels", Hint: "Add a label", free: true, Pos: 7},
				{Name: "untag", Field: "remove_labels", Hint: "Remove a label", free: true, Pos: 8},
			}},
		{Key: "assignee", Names: []string{"assignee"}, Type: FieldUser, Class: fcEnum, Filter: jqlAssignee, Hint: "Person", Values: "assignee",
			Sort: []string{"assignee"}, Order: ordText("t.assignee"),
			Bulk: []BulkParam{{Name: "assignee", Pos: 1, Panel: &BulkPanel{Size: 12, Ph: "bulk.assignee", Aria: "bulk.assignee_aria", Hint: "bulk.assignee_hint", What: "bf_assignee", Clear: true}}},
			Pos:  FieldPos{Names: 6, Suggest: 6, Order: 11, Col: 5},
			Col:  &ListCol{Key: "assignee", Label: "Assignee", Order: "assignee", Hide: true},
			Cmd: []CmdWord{
				{Name: "for", Field: "assignee", Hint: "Assign to me or a name", free: true, Pos: 2},
				{Name: "assignee", Field: "assignee", Hint: "Assign to me, a name or none", free: true, Pos: 3},
			}},
		{Key: "priority", Names: []string{"priority"}, Type: FieldEnum, Class: fcPriority, Filter: jqlPriority, Hint: "P0 is highest",
			Sort: []string{"priority"}, Order: OrdNum("t.priority"),
			Bulk: []BulkParam{{Name: "priority", Pos: 2, Panel: &BulkPanel{Select: []string{"P0", "P1", "P2", "P3"}, Ph: "bulk.priority", Aria: "bulk.priority_aria", What: "bf_priority"}}},
			Rest: []RestField{{"priority", RestString}}, Pos: FieldPos{Names: 7, Suggest: 7, Order: 2, Col: 4},
			Col: &ListCol{Key: "priority", Label: "Priority", Order: "priority"},
			Cmd: []CmdWord{{Name: "priority", Field: "priority", Hint: "P0–P3 or Critical, High, Normal, Low", Pos: 4}}},
		{Key: "sprint", Names: []string{"sprint"}, Type: FieldEnum, Class: fcEnum, Filter: jqlSprint, Hint: "Sprint", Values: "sprint",
			Bulk: []BulkParam{{Name: "sprint", Pos: 3, Panel: &BulkPanel{Size: 14, Ph: "bulk.sprint", Aria: "bulk.sprint_aria", Hint: "bulk.sprint_hint", What: "bf_sprint"}}},
			Rest: []RestField{{"sprint", RestString}},
			Pos:  FieldPos{Names: 8, Suggest: 8},
			Cmd:  []CmdWord{{Name: "sprint", Field: "sprint", Hint: "current, next, backlog or a name", numeric: true, Pos: 5}}},
		{Key: "sprintCount", Names: []string{"sprintcount"}, Type: FieldNumber, Class: FcNumber, Filter: jqlSprintCount, Hint: "How many sprints the issue went through",
			Pos: FieldPos{Names: 23, Suggest: 23}},
		{Key: "fixVersion", Names: []string{"fixversion", "version", "release"}, Type: FieldEnum, Class: fcEnum, Filter: jqlFixVersion, Hint: "Release", Values: "version",
			Bulk: []BulkParam{{Name: "fix_version", Pos: 4, Panel: &BulkPanel{Size: 10, Ph: "bulk.release", Aria: "bulk.release_aria", Hint: "bulk.release_hint", What: "bf_release"}}},
			Rest: []RestField{{"fix_version", RestString}},
			Pos:  FieldPos{Names: 9, Suggest: 9},
			Cmd:  []CmdWord{{Name: "version", Field: "fix_version", Hint: "Release name or none", numeric: true, Pos: 6}}},
		{Key: "text", Names: []string{"text"}, Type: FieldText, Class: fcText, Filter: jqlText("t.search"), Hint: "Title, description, comments",
			Pos: FieldPos{Names: 10, Suggest: 12}},
		{Key: "title", Names: []string{"title", "summary"}, Type: FieldText, Class: fcText, Filter: jqlText("ulower(t.title)"), Hint: "Title contains",
			Sort: []string{"title", "summary"}, Order: ordText("t.title"), Pos: FieldPos{Names: 11, Suggest: 13, Order: 13, Col: 2},
			Col: &ListCol{Key: "summary", Label: "Summary", Order: "title", Fixed: true}},
		{Key: "description", Names: []string{"description"}, Type: FieldText, Class: fcText, Filter: jqlText("ulower(t.description)"), Hint: "Description contains",
			Pos: FieldPos{Names: 12, Suggest: 20}},
		{Key: "created", Names: []string{"created"}, Type: FieldDate, Class: fcDate, Filter: jqlTime("t.created_at"), Hint: "Date",
			Sort: []string{"created"}, Order: OrdNum("t.id"), Pos: FieldPos{Names: 13, Suggest: 14, Order: 3}},
		{Key: "updated", Names: []string{"updated"}, Type: FieldDate, Class: fcDate, Filter: jqlTime("t.updated_at"), Hint: "Date",
			Sort: []string{"updated"}, Order: OrdNum("t.updated_at"), Pos: FieldPos{Names: 14, Suggest: 15, Order: 4, Col: 7},
			Col: &ListCol{Key: "updated", Label: "Updated", Order: "updated", Desc: true, Hide: true}},
		{Key: "resolved", Names: []string{"resolved"}, Type: FieldDate, Class: fcDateEmpty, Filter: jqlTime("t.done_at"), Hint: "Date done",
			Sort: []string{"resolved"}, Order: ordNullsLast("t.done_at"), Pos: FieldPos{Names: 15, Suggest: 16, Order: 14}},
		{Key: "due", Names: []string{"due"}, Type: FieldDate, Class: fcDateEmpty, Filter: jqlDue, Hint: "Date",
			Sort: []string{"due"}, Order: ordNullsLast("t.due"), Pos: FieldPos{Names: 16, Suggest: 17, Order: 6}},
		{Key: "start", Names: []string{"start", "startdate"}, Type: FieldDate, Class: fcDateEmpty, Filter: jqlStart,
			Sort: []string{"start", "startdate"}, Order: ordNullsLast("t.start_date")},
		{Key: "key", Names: []string{"key", "id", "issue", "issuekey"}, Type: FieldKey, Class: fcKey, Filter: jqlKey, Hint: "Issue key", Values: "issue",
			Sort: []string{"key", "id"}, Order: OrdNum("t.id"), Pos: FieldPos{Names: 17, Suggest: 19, Order: 5, Col: 1},
			Col: &ListCol{Key: "id", Label: "ID", Order: "key", Fixed: true}}, // j/k/x ходят по ссылкам ID
		{Key: "parent", Names: []string{"parent"}, Type: FieldKey, Class: fcEnum, Filter: jqlParent, Hint: "Epic or parent issue", Values: "epic",
			Bulk: []BulkParam{{Name: "parent", Pos: 7}}, Rest: []RestField{{"parent", RestRef}},
			Pos: FieldPos{Names: 18, Suggest: 10},
			Cmd: []CmdWord{{Name: "parent", Field: "parent", Hint: "Parent task key", free: true, Pos: 11}}},
		{Key: "estimate", Names: []string{"estimate", "points", "storypoints"}, Type: FieldNumber, Class: FcNumber, Filter: JqlPoints, Hint: "Story points",
			Sort: []string{"estimate", "points"}, Order: ordNullsLast("t.points"),
			Bulk: []BulkParam{{Name: "estimate", Pos: 6}}, Rest: []RestField{{"estimate", RestNumber}}, Pos: FieldPos{Names: 19, Suggest: 18, Order: 9, Col: 6},
			Col: &ListCol{Key: "sp", Label: "SP", Order: "estimate", Num: true, Hide: true},
			Cmd: []CmdWord{{Name: "estimate", Field: "estimate", Hint: "Story points: 1, 2, 3, 5, 8, 13", Pos: 10}}},
		{Key: "blocked", Names: []string{"blocked"}, Type: FieldBool, Class: fcBool, Filter: jqlBlocked, Hint: "Has open blockers",
			Pos: FieldPos{Names: 20, Suggest: 11}},
		{Key: "dor", Names: []string{"dor"}, Type: FieldEnum, Class: fcEnum, Filter: jqlChecklist(store.FieldDoR), Hint: "Ready checklist: met, unmet", Values: "checklist",
			Pos: FieldPos{Names: 21, Suggest: 21}},
		{Key: "dod", Names: []string{"dod"}, Type: FieldEnum, Class: fcEnum, Filter: jqlChecklist(store.FieldDoD), Hint: "Done checklist: met, unmet", Values: "checklist",
			Pos: FieldPos{Names: 22, Suggest: 22}},
		// Только приведение типов REST: поля задачи, которых нет ни в JQL, ни в списках.
		{Key: "value", Type: FieldNumber, Internal: true, Rest: []RestField{{"value", RestNumber}}},
		{Key: "estimate_hours", Type: FieldNumber, Internal: true, Rest: []RestField{{"estimate_hours", RestNumber}}},
		{Key: "remaining_hours", Type: FieldNumber, Internal: true, Rest: []RestField{{"remaining_hours", RestHours}}},
		// Только сортировка: порядок ранга доски.
		{Key: "rank", Type: FieldNumber, Sort: []string{"rank"}, Order: OrdNum("t.rank"), Pos: FieldPos{Order: 1}},
	}
	for i := range fs {
		fs[i].System = true
	}
	return fs
}

// RebuildFieldTables пересобирает таблицы из fieldRegistry. Вызывается при старте и тестом после того,
// как он добавил или убрал дескриптор.
func RebuildFieldTables() {
	fieldByName = map[string]*FieldDesc{}
	fieldBySort = map[string]*FieldDesc{}
	JqlFields = map[string]jqlFieldFn{}
	JqlOrder = map[string][]jqlOrderTerm{}
	SuggestFields = nil
	ListCols = nil
	CmdWords = nil
	BulkParams = nil
	RestFields = map[string]RestKind{}
	for i := range FieldRegistry {
		f := &FieldRegistry[i]
		for _, n := range f.Names {
			fieldByName[n] = f
			if f.Filter != nil {
				JqlFields[n] = f.Filter
			}
		}
		for _, n := range f.Sort {
			fieldBySort[n] = f
			JqlOrder[n] = f.Order
		}
	}
	by := func(pick func(FieldPos) int) []*FieldDesc {
		var out []*FieldDesc
		for i := range FieldRegistry {
			if pick(FieldRegistry[i].Pos) > 0 {
				out = append(out, &FieldRegistry[i])
			}
		}
		sort.SliceStable(out, func(a, b int) bool { return pick(out[a].Pos) < pick(out[b].Pos) })
		return out
	}
	var names []string
	for _, f := range by(func(p FieldPos) int { return p.Names }) {
		names = append(names, f.Key)
	}
	JqlFieldNames = strings.Join(names, ", ")
	for _, f := range by(func(p FieldPos) int { return p.Suggest }) {
		SuggestFields = append(SuggestFields, struct{ Name, hint string }{f.Key, f.Hint})
	}
	names = nil
	for _, f := range by(func(p FieldPos) int { return p.Order }) {
		names = append(names, f.Sort[0])
	}
	JqlOrderNames = strings.Join(names, ", ")
	for _, f := range by(func(p FieldPos) int { return p.Col }) {
		ListCols = append(ListCols, *f.Col)
	}
	var cw []CmdWord
	for i := range FieldRegistry {
		cw = append(cw, FieldRegistry[i].Cmd...)
	}
	sort.SliceStable(cw, func(a, b int) bool { return cw[a].Pos < cw[b].Pos })
	CmdWords = cw
	for i := range FieldRegistry {
		BulkParams = append(BulkParams, FieldRegistry[i].Bulk...)
		for _, r := range FieldRegistry[i].Rest {
			RestFields[r.Name] = r.Kind
		}
	}
	sort.SliceStable(BulkParams, func(a, b int) bool { return BulkParams[a].Pos < BulkParams[b].Pos })
}

// BulkNothingMsg — текст отказа пакетной правки, когда не задано ни одного изменения. Перечень параметров — из реестра.
func BulkNothingMsg() string {
	e := bulkNothingErr().(*i18n.MsgError)
	return i18n.MsgText(i18n.LangEN, e.Key, e.Args)
}

func bulkNothingErr() error {
	names := []string{"status/category"}
	for _, b := range BulkParams {
		names = append(names, b.Name)
	}
	n := len(names)
	return i18n.Invalid("err.bulk.nothing", strings.Join(names[:n-1], ", "), names[n-1])
}

// bulkPanelField — поле панели пакетной правки для шаблона.
type bulkPanelField struct {
	Name string
	BulkPanel
}

// BulkPanelFields — поля панели «Fields» в порядке параметров; параметры без панели пропускаются.
func BulkPanelFields() []bulkPanelField {
	var out []bulkPanelField
	for _, b := range BulkParams {
		if b.Panel != nil {
			out = append(out, bulkPanelField{Name: b.Name, BulkPanel: *b.Panel})
		}
	}
	return out
}

// RestMode — чем приведение для создания задачи отличается от приведения для PATCH.
type RestMode int

const (
	RestCreate RestMode = iota // POST /api/tasks: пустое число — поле не задано, «#» в начале срезается
	RestPatch                  // PATCH /api/tasks/{id}: пустое число — 0 (снять), parent разбирается отдельно
)

// CoerceREST приводит значения тела запроса по реестру: число вместо строки и
// наоборот, как присылают формы и curl. Возвращает parent, вынутый из тела (nil — не присылали).
func CoerceREST(raw map[string]json.RawMessage, mode RestMode) *string {
	var parent *string
	for k, kind := range RestFields {
		v, ok := raw[k]
		if !ok {
			continue
		}
		switch kind {
		case RestString:
			if len(v) > 0 && v[0] != '"' && string(v) != "null" {
				raw[k] = json.RawMessage(strconv.Quote(string(v)))
			}
		case RestNumber:
			if len(v) > 1 && v[0] == '"' {
				var str string
				json.Unmarshal(v, &str)
				if mode == RestCreate {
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
		case RestHours:
			if mode == RestPatch && len(v) > 1 && v[0] == '"' {
				var str string
				json.Unmarshal(v, &str)
				if str = strings.TrimSpace(strings.ReplaceAll(str, ",", ".")); str == "" {
					str = "-1" // снять явный остаток
				}
				raw[k] = json.RawMessage(str)
			}
		case RestRef:
			if mode == RestCreate {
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

// ApiField — поле для /api/fields. Ответ предварительный.
type ApiField struct {
	JQL     string    `json:"jql"`
	Names   []string  `json:"names"`
	Type    FieldType `json:"-"`
	System  bool      `json:"system"`
	Filter  bool      `json:"filter"`
	Sort    []string  `json:"sort,omitempty"`
	Values  string    `json:"values,omitempty"`
	Hint    string    `json:"hint,omitempty"`
	Column  string    `json:"column,omitempty"`
	Command []string  `json:"command,omitempty"`
}

func RegistryJSON() []ApiField {
	out := make([]ApiField, 0, len(FieldRegistry))
	for i := range FieldRegistry {
		f := &FieldRegistry[i]
		if f.Internal {
			continue
		}
		af := ApiField{JQL: f.Key, Names: f.Names, Type: f.Type, System: f.System, Filter: f.Filter != nil,
			Sort: f.Sort, Values: f.Values, Hint: f.Hint}
		if af.Names == nil {
			af.Names = []string{}
		}
		if f.Col != nil {
			af.Column = f.Col.Key
		}
		for _, c := range f.Cmd {
			af.Command = append(af.Command, c.Name)
		}
		out = append(out, af)
	}
	return out
}
