package issue

import (
	"context"
	"time"
)

// RulePass is the answer of a rule that lets the change pass in silence.
const RulePass = "pass"

// ExtensionAnswer is one answer of a rule as the list of the latest ones keeps it: never a text, neither of the issue
// nor of the rule.
type ExtensionAnswer struct {
	Extension, At, Who string
	Task               int64  // 0: the issue was not there yet
	From, To           string // keys of the statuses, From is "" for a new issue
	Kind               string
	Took               time.Duration
}

// ExtensionAnswerRow is an answer with what the reader sees of its issue now.
type ExtensionAnswerRow struct {
	ExtensionAnswer
	Project, Key       string // "" when the issue is gone or out of sight
	FromLabel, ToLabel string
}

type ExtensionAnswers interface {
	// AddExtensionAnswers keeps the latest of each extension. It is not a write of the board: no lock, no history.
	AddExtensionAnswers(ctx context.Context, list []ExtensionAnswer, keep int) error
	// LatestExtensionAnswers go newest first.
	LatestExtensionAnswers(ctx context.Context, id string, limit int) ([]ExtensionAnswerRow, error)
}
