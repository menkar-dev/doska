package luaapi

// Validate is the function doska.validate and the point of a manifest that goes with it.
const Validate = "validate"

// events a check may name
const (
	EventCreate      = "create"
	EventStatus      = "status"
	EventSprintEnter = "sprint.enter"
	EventSprintLeave = "sprint.leave"
)

// why an issue leaves a sprint
const (
	WhyRemoved   = "removed"
	WhyMoved     = "moved"
	WhyPostponed = "postponed"
)

// who makes a change
const (
	ByPerson    = "person"
	ByAgent     = "agent"
	ByExtension = "extension"
)

const (
	AnswerWarn   = "warn"
	AnswerRefuse = "refuse"
	// AnswerPass is only for a setting that an answer refers to.
	AnswerPass = "pass"
)

// words of the table that the code asks about by name
const (
	WordRun      = "run"
	WordNeed     = "need"
	WordStop     = "stop"
	WordSay      = "say"
	WordAnswer   = "answer"
	WordSettings = "settings"
)

// values that a table refers to
const (
	RefWho     = "@who"
	RefSetting = "@settings."
)

const (
	ValuesEvent    = "event"
	ValuesWhy      = "why"
	ValuesTests    = "tests"
	ValuesPull     = "pull"
	ValuesEstimate = "estimate"
	ValuesList     = "checklist"
	ValuesAnswer   = "answer"
)

func init() {
	ValueSets[ValuesEvent] = []string{EventCreate, EventStatus, EventSprintEnter, EventSprintLeave}
	ValueSets[ValuesWhy] = []string{WhyRemoved, WhyMoved, WhyPostponed}
	ValueSets[ValuesTests] = []string{"passed", "running", "failed", ""}
	ValueSets[ValuesPull] = []string{"open", "merged", "closed"}
	ValueSets[ValuesEstimate] = []string{"points", "hours"}
	ValueSets[ValuesList] = []string{"dor", "dod"}
	ValueSets[ValuesAnswer] = []string{AnswerRefuse, AnswerWarn}
}

// ClassCheck is the class of the table of doska.validate.
const ClassCheck = "doska.Validate"

// TableClasses are the words of the tables. A list means any of its values, and a text "@settings.key" is the value of
// that setting in the project.
var TableClasses = []Class{
	{Name: ClassCheck, Doc: "One check: first when it is asked, then what it asks for. It changes nothing.", Fields: []Field{
		{Name: "event", Type: "string|string[]", Doc: "create, status, sprint.enter or sprint.leave.", Values: ValuesEvent},
		{Name: "from", Type: "string|doska.StatusIs|(string|doska.StatusIs)[]", Optional: true, Doc: "The status before: its key or its category.", Values: ValuesStatus},
		{Name: "to", Type: "string|doska.StatusIs|(string|doska.StatusIs)[]", Optional: true, Doc: "The status after: its key or its category.", Values: ValuesStatus},
		{Name: "why", Type: "string|string[]", Optional: true, Doc: "Why it leaves a sprint: removed, moved or postponed.", Values: ValuesWhy},
		{Name: "type", Type: "string|string[]", Optional: true, Doc: "Type of the issue.", Values: ValuesType},
		{Name: "priority", Type: "string|string[]", Optional: true, Doc: "P0 (highest) to P3.", Values: ValuesPriority},
		{Name: "label", Type: "string|string[]", Optional: true, Doc: "The issue has the label.", Values: ValuesLabel},
		{Name: "assignee", Type: "string|string[]", Optional: true, Doc: "Name of the assignee; @who is the one who makes the change."},
		{Name: WordSettings, Type: "table<string, string|number|boolean>", Optional: true, Doc: "Values that settings of the project have."},
		{Name: WordNeed, Type: "doska.Need", Optional: true, Doc: "What must be there, all of it; if not, the answer is given."},
		{Name: WordStop, Type: "boolean", Optional: true, Doc: "true: the answer is given whenever the check is asked."},
		{Name: WordRun, Type: "fun(e: doska.Event): doska.Answer?", Optional: true, Doc: "A function in place of need, when words are not enough."},
		{Name: WordAnswer, Type: "string", Optional: true, Doc: "refuse (when left out), warn, or a setting that says refuse, warn or pass.", Values: ValuesAnswer},
		{Name: WordSay, Type: "string", Optional: true, Doc: "The text of the answer, with {places}; required with need and stop."},
	}},
	{Name: "doska.StatusIs", Doc: "A property of a status.", Fields: []Field{
		{Name: "category", Type: "string|string[]", Doc: "backlog, active, waiting, done or cancelled.", Values: ValuesCategory},
	}},
	{Name: "doska.Need", Doc: "What an issue must have.", Fields: []Field{
		{Name: "estimate", Type: "boolean|string|string[]", Optional: true, Doc: "points, hours; true is either.", Values: ValuesEstimate},
		{Name: "assignee", Type: "boolean|string|string[]", Optional: true, Doc: "true is anybody; @who is the one who makes the change."},
		{Name: "label", Type: "string|string[]", Optional: true, Doc: "One of the labels.", Values: ValuesLabel},
		{Name: "checklist", Type: "string|string[]", Optional: true, Doc: "dor or dod: its required items are ticked.", Values: ValuesList},
		{Name: "pull_request", Type: "boolean|string|string[]", Optional: true, Doc: "A linked pull request: open, merged, closed; true is any.", Values: ValuesPull},
		{Name: "tests", Type: "string|string[]", Optional: true, Doc: "Result of the tests of every open pull request; an empty text is none.", Values: ValuesTests},
		{Name: "subtasks", Type: `"closed"`, Optional: true, Doc: "Every subtask is closed."},
		{Name: "comment", Type: "boolean", Optional: true, Doc: "true: a comment comes with the change."},
	}},
}

// Places are what a text of a check may have in braces, {settings.key} aside.
var Places = []string{"issue", "title", "from", "to", "who", "assignee", "sprint", "items", "pull", "subtasks"}

// PlaceSetting is before the key of a setting in braces.
const PlaceSetting = "settings."
