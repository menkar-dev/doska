// Package luaapi describes the script interface of extensions. The engine's binding, doska.lua, the test runner and the
// tables of the docs follow this description or are tested against it.
package luaapi

import (
	"slices"
	"strings"
)

// Version is what "api" in a manifest names. Inside a version things are only added.
const Version = 1

// Field of a class; Type is written as LuaLS writes it.
type Field struct {
	Name, Type string
	Optional   bool
	Doc        string
	// Values names the set the editor offers for the text, "" when any text goes.
	Values string
	// Made: the board gives it, a test does not.
	Made bool
}

// sets of values; statuses and labels are the board's own, the others are in ValueSets
const (
	ValuesStatus   = "status"
	ValuesLabel    = "label"
	ValuesCategory = "category"
	ValuesType     = "type"
	ValuesPriority = "priority"
)

var ValueSets = map[string][]string{
	ValuesCategory: {"backlog", "active", "waiting", "done", "cancelled"},
	ValuesType:     {"task", "bug", "story", "epic", "subtask"},
	ValuesPriority: {"P0", "P1", "P2", "P3"},
}

type Class struct {
	Name, Doc string
	Fields    []Field
}

// Point is a place where the board asks an extension.
type Point struct {
	Name     string // as a manifest names it
	Register string // the function under doska that takes the rule
	Event    string // the class the rule gets
	Doc      string
	// Table: the function takes a name and then a table of this class.
	Table string
	// Old: it works, and a new rule is written with the named one.
	Old string
}

// Answer is a function under doska that makes the verdict a rule returns.
type Answer struct{ Name, Doc string }

const RuleStatus = "rule.status"

// types of a setting, as a manifest names them
const (
	SettingText    = "text"
	SettingNumber  = "number"
	SettingBoolean = "boolean"
	SettingChoice  = "choice"
)

var SettingTypes = []string{SettingText, SettingNumber, SettingBoolean, SettingChoice}

// Settings is the table doska.settings.
var Settings = Field{Name: "settings", Type: "table<string, string|number|boolean>",
	Doc: "The values of the settings of the manifest in the project, by key; a setting without a value is nil."}

var Points = []Point{
	{Name: RuleStatus, Register: "rule.status", Event: "doska.Event",
		Doc: "Asked before the status of an issue changes. Return nothing to let it pass.", Old: Validate},
	{Name: Validate, Register: Validate, Event: "doska.Event", Table: ClassCheck,
		Doc: "A check before a change: it lets it pass, warns or refuses, and changes nothing."},
}

var Answers = []Answer{
	{Name: "warn", Doc: "The move needs a confirmation; the text is shown to the person."},
	{Name: "refuse", Doc: "The move is not made; the text is shown to the person."},
}

// Classes are what a rule sees.
var Classes = []Class{
	{Name: "doska.Event", Doc: "One change of an issue.", Fields: []Field{
		{Name: "event", Type: "string", Doc: "create, status, sprint.enter or sprint.leave.", Values: ValuesEvent},
		{Name: "issue", Type: "doska.Issue", Doc: "The issue as it will be after the change."},
		{Name: "from", Type: "doska.Status", Doc: "The status it leaves; key and label are empty for a new issue."},
		{Name: "to", Type: "doska.Status", Doc: "The status it moves to; the one it stays in when only the sprint changes."},
		{Name: "who", Type: "string", Doc: "Name of the person or agent who makes the change."},
		{Name: "by", Type: `"person"|"agent"|"extension"`, Doc: "Who makes the change, as the board knows it."},
		{Name: "today", Type: "string", Doc: "Date of the board, YYYY-MM-DD."},
		{Name: "comment", Type: "string", Doc: "The comment that comes with the change; empty when there is none."},
		{Name: "sprint", Type: "string", Doc: "The sprint it enters or leaves; empty at other events."},
		{Name: "why", Type: "string", Doc: "Why it leaves a sprint: removed, moved or postponed; empty at other events.", Values: ValuesWhy},
	}},
	{Name: "doska.Issue", Doc: "The issue. A text that is not set is empty; a number that is not set is nil.", Fields: []Field{
		{Name: "key", Type: "string", Doc: "Like DEMO-12; empty for a new issue."},
		{Name: "type", Type: "string", Doc: "task, bug, story, epic or subtask.", Values: ValuesType},
		{Name: "title", Type: "string"},
		{Name: "description", Type: "string"},
		{Name: "project", Type: "string", Doc: "Key of the project."},
		{Name: "priority", Type: "string", Doc: "P0 (highest) to P3.", Values: ValuesPriority},
		{Name: "assignee", Type: "string"},
		{Name: "due", Type: "string", Doc: "Date, YYYY-MM-DD."},
		{Name: "start_date", Type: "string", Doc: "Date, YYYY-MM-DD."},
		{Name: "sprint", Type: "string", Doc: "Name of the sprint."},
		{Name: "fix_version", Type: "string", Doc: "Name of the release."},
		{Name: "estimate", Type: "integer", Optional: true, Doc: "Story points."},
		{Name: "estimate_hours", Type: "number", Optional: true, Doc: "Estimate in hours."},
		{Name: "value", Type: "integer", Optional: true, Doc: "Value of the issue."},
		{Name: "fields", Type: "table<string, any>", Doc: "Custom fields by key."},
		{Name: "checklists", Type: "doska.Checklists", Doc: "Definition of Ready and of Done."},
		{Name: "labels", Type: "string[]", Values: ValuesLabel},
		{Name: "blockers_open", Type: "integer", Doc: "How many issues that block this one are not closed."},
		{Name: "branches", Type: "string[]", Doc: "Git branches linked to the issue."},
		{Name: "pulls", Type: "doska.Pull[]", Doc: "Pull requests linked to the issue."},
		{Name: "status", Type: "doska.Status", Doc: "The status after the change, the same as e.to.", Made: true},
		{Name: "closed", Type: "boolean", Doc: "That status is done or cancelled.", Made: true},
		{Name: "parent", Type: "string", Doc: "Key of the parent; empty when there is none or it is in another project."},
		{Name: "subtasks_open", Type: "integer", Doc: "How many subtasks are not closed."},
		{Name: "url", Type: "string", Doc: "Address of the issue; empty when the board does not know its own.", Made: true},
	}},
	{Name: "doska.Status", Doc: "A status of the workflow.", Fields: []Field{
		{Name: "key", Type: "string", Values: ValuesStatus},
		{Name: "label", Type: "string", Doc: "The name people see."},
		{Name: "category", Type: "string", Doc: "backlog, active, waiting, done or cancelled.", Values: ValuesCategory},
	}},
	{Name: "doska.Checklists", Doc: "The checklists of an issue.", Fields: []Field{
		{Name: "dor", Type: "doska.Check[]", Doc: "Definition of Ready."},
		{Name: "dod", Type: "doska.Check[]", Doc: "Definition of Done."},
	}},
	{Name: "doska.Check", Doc: "One item of a checklist.", Fields: []Field{
		{Name: "text", Type: "string"},
		{Name: "required", Type: "boolean"},
		{Name: "done", Type: "boolean"},
	}},
	{Name: "doska.Pull", Doc: "A pull request.", Fields: []Field{
		{Name: "number", Type: "integer"},
		{Name: "title", Type: "string"},
		{Name: "state", Type: `"open"|"merged"|"closed"`},
		{Name: "tests", Type: `""|"running"|"passed"|"failed"`, Doc: "Result of the checks; empty when there are none."},
		{Name: "branch", Type: "string", Doc: "Empty for a branch of a fork."},
	}},
}

// TestClasses are what the files under tests/ give to test and board.
var TestClasses = []Class{
	{Name: "doska.Case", Doc: "One change to try and the answer expected.", Fields: []Field{
		{Name: "event", Type: "string", Optional: true, Doc: `"status" when not given.`, Values: ValuesEvent},
		{Name: "rule", Type: "string", Optional: true, Doc: "Name of the only check to ask; all of them when not given."},
		{Name: "issue", Type: "doska.CaseIssue|string", Optional: true, Doc: "What differs from an empty task, or the key of an issue of the board."},
		{Name: "from", Type: "string", Doc: `Key of the status before; "" for a new issue.`, Values: ValuesStatus},
		{Name: "to", Type: "string", Doc: "Key of the status after.", Values: ValuesStatus},
		{Name: "who", Type: "string", Optional: true, Doc: `"tester" when not given.`},
		{Name: "by", Type: `"person"|"agent"|"extension"`, Optional: true, Doc: `"person" when not given.`},
		{Name: "comment", Type: "string", Optional: true, Doc: "The comment that comes with the change."},
		{Name: "sprint", Type: "string", Optional: true, Doc: "The sprint it enters or leaves."},
		{Name: "why", Type: "string", Optional: true, Doc: `Why it leaves a sprint; "removed" when not given.`, Values: ValuesWhy},
		{Name: "settings", Type: Settings.Type, Optional: true, Doc: "Values of settings; the others have their defaults."},
		{Name: "want", Type: `"pass"|"warn"|"refuse"`, Doc: "The answer expected."},
		{Name: "text", Type: "string", Optional: true, Doc: "A part of the text of the warning or refusal."},
	}},
	{Name: "doska.Board", Doc: "The made-up board of a test file.", Fields: []Field{
		{Name: "project", Type: "string", Optional: true, Doc: `"DEMO" when not given.`},
		{Name: "today", Type: "string", Optional: true, Doc: "Date of the board, YYYY-MM-DD; the real one when not given."},
		{Name: "statuses", Type: "doska.CaseStatus[]", Optional: true, Doc: "The statuses of the standard workflow when not given."},
		{Name: "issues", Type: ClassBoardIssue + "[]", Optional: true, Doc: "What the reads of a rule find."},
	}},
}

// caseClasses are what a test may give of what a rule sees: the same fields, every one left out at will.
var caseClasses = map[string]string{
	"doska.Issue": "doska.CaseIssue", "doska.Checklists": "doska.CaseChecklists", "doska.Check": "doska.CaseCheck",
	"doska.Pull": "doska.CasePull", "doska.Status": "doska.CaseStatus",
}

// CaseClasses follow Classes, in their order.
func CaseClasses() []Class {
	var out []Class
	for _, c := range Classes {
		name, ok := caseClasses[c.Name]
		if !ok {
			continue
		}
		part := Class{Name: name, Doc: c.Doc + " In a test every field is optional."}
		for _, f := range c.Fields {
			if f.Made {
				continue
			}
			f.Optional = true
			elem, list := strings.CutSuffix(f.Type, "[]")
			if to, ok := caseClasses[elem]; ok {
				f.Type = to
				if list {
					f.Type += "[]"
				}
			}
			part.Fields = append(part.Fields, f)
		}
		out = append(out, part)
	}
	return out
}

// All is every class of doska.lua.
func All() []Class {
	return slices.Concat(Classes, ReadClasses(), TableClasses, CaseClasses(), TestClasses, []Class{BoardIssueClass()})
}

func Find(name string) (Class, bool) {
	for _, c := range All() {
		if c.Name == name {
			return c, true
		}
	}
	return Class{}, false
}
