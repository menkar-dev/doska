// Package intake — чтение чужих выгрузок задач в одну промежуточную модель (Batch). Только чистый код: ни базы, ни
// HTTP, ни правил доски. Новый источник — новый читатель, дающий тот же Batch.
package intake

import "time"

// Пределы файла. Память разбора ограничена ими же: ячеек не больше MaxCells.
const (
	MaxBytes   = 20 << 20
	MaxItems   = 10000
	MaxColumns = 1000
	MaxCell    = 1 << 20
	MaxCells   = 3_000_000
)

// Источники.
const (
	SourceJira = "jira"
	SourceCSV  = "csv"
)

// Item — одна задача выгрузки: значения как в файле, даты уже разобраны.
type Item struct {
	Row      int // номер записи в файле, с 1 (без заголовка)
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
	// Parents — кандидаты в родители по порядку: ключ или числовой id источника.
	Parents                    []string
	Due                        string // ГГГГ-ММ-ДД или пусто
	Created, Updated, Resolved *time.Time
	Comments                   []Comment
	Links                      []Link
	Versions                   []string // исправлено в версии; последняя — та, что возьмёт доска
	Sprints                    []string
	Attached                   []string // имена вложений: они не переносятся
	// BadDates — значения дат, не прочитанные выбранным форматом.
	BadDates []string
}

// Comment — ячейка комментария «дата;автор;текст». Не подошедшая под форму остаётся целиком в Text (Whole).
type Comment struct {
	Author, Text string
	At           *time.Time
	Whole        bool
}

// Link — связь из колонки «Inward/Outward issue link (Тип)»: Outward — «эта задача тип Key».
type Link struct {
	Type    string
	Outward bool
	Key     string
}

// Batch — задачи выгрузки в порядке файла.
type Batch struct {
	Source string
	Items  []Item
	// HasKey — в файле есть колонка ключа: без неё повторный импорт заведёт дубли.
	HasKey bool
}
