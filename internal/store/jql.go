package store

// JQLQuery — скомпилированный запрос.
type JQLQuery struct {
	Where    string
	Args     []any
	Order    string
	Projects bool // в запросе есть project — архивные проекты не прячем
}
