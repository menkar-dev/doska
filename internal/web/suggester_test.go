package web

import (
	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/store"
)

func suggester(s *store.Store) *jql.Suggester { return jql.NewSuggester(s.SuggestRepo(), s) }
