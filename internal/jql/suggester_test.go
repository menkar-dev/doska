package jql

import "github.com/menkar-dev/doska/internal/store"

// как service.New
func suggester(s *store.Store) *Suggester { return NewSuggester(s.SuggestRepo(), s) }
