package store

// JQLQuery — скомпилированный запрос.
// JQLFacts — что в запросе названо значениями: по ним решается, можно ли показать чужой сохранённый фильтр.
type JQLFacts struct {
	NamesProject bool     // условие project = / in без отрицания
	Free         bool     // text, title, description или assignee: значение проверить нечем
	Versions     []string // значения fixVersion, как набраны
	VersionIDs   []int64
	Tasks        []int64 // задачи из key и parent; -1 — ключа нет
}

type JQLQuery struct {
	Where    string
	Args     []any
	Order    string
	Projects bool // в запросе есть project — архивные проекты не прячем
}
