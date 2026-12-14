package web

import (
	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/store"
)

// suggester собирает подсказки над настоящим хранилищем, как service.New.
func suggester(s *store.Store) *jql.Suggester { return jql.NewSuggester(s.SuggestRepo(), s) }
