package jql

import (
	"context"

	"github.com/menkar-dev/doska/internal/issue"
)

// TaskRefs — разбор ссылки на задачу (число или ключ) в номер; его делает домен задач.
type TaskRefs interface {
	ResolveAny(ctx context.Context, v any) (int64, error)
}

// Suggester — подсказки JQL, подсказки и разбор команд. Справочники читает через порты, без SQL и без хранилища.
type Suggester struct {
	repo  issue.SuggestRepo
	tasks TaskRefs
}

// NewSuggester собирает Suggester из портов; зовёт его точка сборки сервисов.
func NewSuggester(repo issue.SuggestRepo, tasks TaskRefs) *Suggester {
	return &Suggester{repo: repo, tasks: tasks}
}
