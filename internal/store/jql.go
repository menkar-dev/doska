package store

type JQLFacts struct {
	NamesProject bool     // project = or in, not negated
	Free         bool     // text, title, description or assignee: the value cannot be checked
	Versions     []string // fixVersion values as typed
	VersionIDs   []int64
	Tasks        []int64 // from key and parent, -1 for a missing key
}

type JQLQuery struct {
	Where    string
	Args     []any
	Order    string
	Projects bool // the query names project, so archived projects are not hidden
}
