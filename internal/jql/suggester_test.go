package jql

import "github.com/menkar-dev/doska/internal/store"

// as service.New does
func suggester(s *store.Store) *Suggester { return NewSuggester(s.SuggestRepo(), s) }
