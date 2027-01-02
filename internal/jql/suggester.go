package jql

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

type TaskRefs interface {
	ResolveAny(ctx context.Context, v any) (int64, error)
}

// No SQL and no store, ports only.
type Suggester struct {
	repo  issue.SuggestRepo
	tasks TaskRefs
}

func NewSuggester(repo issue.SuggestRepo, tasks TaskRefs) *Suggester {
	return &Suggester{repo: repo, tasks: tasks}
}
