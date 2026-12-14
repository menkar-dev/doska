package issue

// AuditEntry — запись журнала настроек; Text — на языке читателя.
type AuditEntry struct {
	ID      int64
	At      string
	Author  string
	Subject string
	Text    string
}

// AuditQuery — страница журнала: After — id последней выданной записи (0 — с начала), Asc — от старых.
type AuditQuery struct {
	After     int64
	Asc       bool
	Limit     int
	WithTotal bool
}

// AuditPage — страница журнала: More — есть ли ещё записи, Total — число всех (если просили).
type AuditPage struct {
	Entries []AuditEntry
	More    bool
	Total   int
}
