package issue

import (
	"context"
	"time"
)

// The rule lets the change pass in silence.
const RulePass = "pass"

// One answer of a rule. It holds no text of the issue or of the rule.
type ExtensionAnswer struct {
	Extension, At, Who string
	Task               int64  // 0: the issue did not exist yet
	From, To           string // status keys; From is "" for a new issue
	Kind               string
	Took               time.Duration
}

type ExtensionAnswerRow struct {
	ExtensionAnswer
	Project, Key       string // "" when the issue is gone or out of sight
	FromLabel, ToLabel string
}

type ExtensionAnswers interface {
	// Keeps the latest per extension. This is no write of the board: no lock, no history.
	AddExtensionAnswers(ctx context.Context, list []ExtensionAnswer, keep int) error
	// Newest first.
	LatestExtensionAnswers(ctx context.Context, id string, limit int) ([]ExtensionAnswerRow, error)
}
