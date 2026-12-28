// Package intake — только чистый код: ни базы, ни HTTP, ни правил доски.
package intake

import "time"

// Память разбора ограничена ими же.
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
	Row      int // с 1, без заголовка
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
	// по порядку: ключ или числовой id источника
	Parents                    []string
	Due                        string // ГГГГ-ММ-ДД или пусто
	Created, Updated, Resolved *time.Time
	Comments                   []Comment
	Links                      []Link
	Versions                   []string // последняя — та, что возьмёт доска
	Sprints                    []string
	Attached                   []string // не переносятся
	// не прочитанные выбранным форматом
	BadDates []string
}

// не подошедшая под форму остаётся целиком в Text (Whole)
type Comment struct {
	Author, Text string
	At           *time.Time
	Whole        bool
}

// Outward — «эта задача тип Key»
type Link struct {
	Type    string
	Outward bool
	Key     string
}

type Batch struct {
	Source string
	Items  []Item
	// без колонки ключа повторный импорт заведёт дубли
	HasKey bool
}
