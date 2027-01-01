package issue

type AuditEntry struct {
	ID      int64
	At      string
	Author  string
	Subject string
	Text    string
}

// After is the id of the last entry returned (0: from the start).
type AuditQuery struct {
	After     int64
	Asc       bool
	Limit     int
	WithTotal bool
}

type AuditPage struct {
	Entries []AuditEntry
	More    bool
	Total   int
}
