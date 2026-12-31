package luaapi

import (
	"fmt"
	"strings"
)

// functions that read the board
const (
	ReadIssue   = "issue"
	ReadRelated = "related"
	ReadSearch  = "search"
)

// how a neighbour is related to an issue
const (
	RelSubtasks     = "subtasks"
	RelBlocks       = "blocks"
	RelBlockedBy    = "blocked_by"
	RelRelatesTo    = "relates_to"
	RelDuplicates   = "duplicates"
	RelDuplicatedBy = "duplicated_by"
)

var Relations = []string{RelSubtasks, RelBlocks, RelBlockedBy, RelRelatesTo, RelDuplicates, RelDuplicatedBy}

const (
	// MaxReads of one call of a check.
	MaxReads = 10
	// MaxFound issues in one answer.
	MaxFound = 50
)

const (
	classFound     = "doska.Found"
	classFoundList = "doska.FoundList"
)

// Reads are under doska and work inside a rule only, not while its file loads.
var Reads = []Function{
	{Name: ReadIssue, Returns: classFound + "|nil",
		Doc:    "An issue of the same project; nil when there is none.",
		Params: []Param{{Name: "key", Type: "string"}}},
	{Name: ReadRelated, Returns: classFound + "[]",
		Doc:    fmt.Sprintf("The neighbours of an issue, the ones not closed first, at most %d.", MaxFound),
		Params: []Param{{Name: "issue", Type: "doska.Issue|" + classFound}, {Name: "kind", Type: `"` + strings.Join(Relations, `"|"`) + `"`}}},
	{Name: ReadSearch, Returns: classFoundList + "|" + classFound + "[]",
		Doc:    fmt.Sprintf("Issues of the same project by JQL, at most %d. Every ? stands for the next value.", MaxFound),
		Params: []Param{{Name: "jql", Type: "string"}, {Name: "...", Type: "string|number|boolean"}}},
}

// notFound are the fields of doska.Issue that a neighbour does not have.
var notFound = map[string]bool{"description": true, "fields": true, "checklists": true, "blockers_open": true,
	"branches": true, "pulls": true, "subtasks_open": true}

// ReadClasses are what the reads give.
func ReadClasses() []Class {
	issue := classOf("doska.Issue")
	found := Class{Name: classFound, Doc: "An issue the board found. One of another project has only hidden and closed.",
		Fields: []Field{{Name: "hidden", Type: "boolean", Doc: "It is in another project: nothing is known but closed."}}}
	for _, f := range issue.Fields {
		if notFound[f.Name] {
			continue
		}
		switch f.Name {
		case "key":
			f.Doc = "Like DEMO-12."
		case "status":
			f.Doc = "Its status now."
		}
		found.Fields = append(found.Fields, f)
	}
	return []Class{found, {Name: classFoundList, Doc: "What a search gives besides its list.", Fields: []Field{
		{Name: "total", Type: "integer", Doc: fmt.Sprintf("How many match, also beyond the first %d.", MaxFound)},
	}}}
}

func classOf(name string) Class {
	for _, c := range Classes {
		if c.Name == name {
			return c
		}
	}
	return Class{}
}

const ClassBoardIssue = "doska.BoardIssue"

// BoardIssueClass is an issue of a made-up board: what a read gives of it, its status by key, and its links.
func BoardIssueClass() Class {
	out := Class{Name: ClassBoardIssue, Doc: "An issue of the made-up board, for the reads of a rule."}
	for _, f := range ReadClasses()[0].Fields {
		switch {
		case f.Name == "status":
			f = Field{Name: "status", Type: "string", Doc: "Key of its status.", Values: ValuesStatus}
		case f.Name == "project":
			f.Optional, f.Doc = true, "The project of the board when not given; one of another project is hidden."
		case f.Name == "hidden" || f.Made:
			continue
		case f.Name != "key":
			f.Optional = true
		}
		out.Fields = append(out.Fields, f)
	}
	for _, rel := range []string{RelBlocks, RelRelatesTo, RelDuplicates} {
		out.Fields = append(out.Fields, Field{Name: rel, Type: "string[]", Optional: true, Doc: "Keys of issues."})
	}
	return out
}

func stubReads(line func(format string, a ...any)) {
	for _, f := range Reads {
		line("")
		line("---%s", f.Doc)
		var names []string
		for _, p := range f.Params {
			line("---@param %s %s", p.Name, p.Type)
			names = append(names, p.Name)
		}
		line("---@return %s", f.Returns)
		line("function doska.%s(%s) end", f.Name, strings.Join(names, ", "))
	}
}
