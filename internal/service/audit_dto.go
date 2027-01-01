package service

import "github.com/menkar-dev/doska/internal/issue"

// ID is left out of JSON; the cursor needs it.
type AuditEntryDTO struct {
	ID      int64  `json:"-"`
	At      string `json:"at"`
	Author  string `json:"author"`
	Subject string `json:"subject"`
	Text    string `json:"text"`
}

type AuditPageDTO struct {
	Entries []AuditEntryDTO
	More    bool
	Total   int
}

func auditEntryDTOs(es []issue.AuditEntry) []AuditEntryDTO {
	out := make([]AuditEntryDTO, len(es))
	for i, e := range es {
		out[i] = AuditEntryDTO{ID: e.ID, At: e.At, Author: e.Author, Subject: e.Subject, Text: e.Text}
	}
	return out
}
