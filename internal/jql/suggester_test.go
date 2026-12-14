package jql

import "github.com/menkar-dev/doska/internal/store"

// suggester собирает Suggester над настоящим хранилищем, как service.New.
func suggester(s *store.Store) *Suggester { return NewSuggester(s.SuggestRepo(), s) }
