package luaapi

// Function is what a rule calls by the way, not to register itself or to answer.
type Function struct {
	Name, Doc string
	Generic   string  // a type parameter of the function, for the language server
	Params    []Param // a name ends with ? when it may be left out
	Returns   string
	// Known: the language server has it as a part of Lua.
	Known bool
}

// UnitWork makes the functions of dates skip Saturdays and Sundays.
const UnitWork = "work"

// Helpers are under doska.
var Helpers = []Function{
	{Name: "pick", Generic: "T", Returns: "T[]",
		Doc: "Those of the list that are equal to a value, have the fields of a table, or for which a function returns true.",
		Params: []Param{{Name: "list", Type: "T[]"},
			{Name: "what", Type: "string|number|boolean|table<string, string|number|boolean>|fun(item: T): boolean"}}},
	{Name: "date_add", Returns: "string",
		Doc:    "The date n days after the given one, before it when n is negative.",
		Params: []Param{{Name: "date", Type: "string"}, {Name: "n", Type: "integer"}, {Name: "unit?", Type: `"` + UnitWork + `"`}}},
	{Name: "date_diff", Returns: "integer",
		Doc:    "How many days from the first date to the second, negative when the second is earlier.",
		Params: []Param{{Name: "from", Type: "string"}, {Name: "to", Type: "string"}, {Name: "unit?", Type: `"` + UnitWork + `"`}}},
}

// Globals are functions of Lua that the board gives in its own way; a file under tests/ has none of them.
var Globals = []Function{
	{Name: "print", Known: true,
		Doc:    "Shown next to the result of a test; on a working board it goes nowhere.",
		Params: []Param{{Name: "...", Type: "any"}}},
	{Name: "require", Returns: "any",
		Doc:    `What another file of the package returned: require "lib.text" is lib/text.lua. Every file runs once.`,
		Params: []Param{{Name: "name", Type: "string"}}},
}
