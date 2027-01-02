// Package intake is pure code: no database, HTTP or board rules.
package intake

import "time"

// These also bound the memory of parsing.
const (
	MaxBytes   = 20 << 20
	MaxItems   = 10000
	MaxColumns = 1000
	MaxCell    = 1 << 20
	MaxCells   = 3_000_000
)

const (
	SourceJira = "jira"
	SourceCSV  = "csv"
)

type Item struct {
	Row      int // from 1, header not counted
	Key, ID  string
	Title    string
	Desc     string
	Type     string
	Status   string
	Priority string
	Estimate string
	Assignee string
	Reporter string
	Labels   []string
	// in order: a key or the numeric id of the source
	Parents                    []string
	Due                        string // YYYY-MM-DD or empty
	Created, Updated, Resolved *time.Time
	Comments                   []Comment
	Links                      []Link
	Versions                   []string // the board takes the last one
	Sprints                    []string
	Attached                   []string // not imported
	// values the chosen format could not read
	BadDates []string
}

// a comment that does not fit the shape stays whole in Text (Whole)
type Comment struct {
	Author, Text string
	At           *time.Time
	Whole        bool
}

// Outward means "this issue <type> Key".
type Link struct {
	Type    string
	Outward bool
	Key     string
}

type Batch struct {
	Source string
	Items  []Item
	// without a key column a repeated import creates duplicates
	HasKey bool
}
