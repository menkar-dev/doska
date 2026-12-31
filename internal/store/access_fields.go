package store

import (
	"context"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// dropHiddenFields removes the events that name a field the reader may not learn of.
func (s *Store) dropHiddenFields(ctx context.Context, entries []Entry) ([]Entry, error) {
	w := issue.WriterOf(ctx)
	if w == nil || w.Admin || len(entries) == 0 {
		return entries, nil
	}
	defs, err := CustomFieldDefs(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	hidden := map[string]bool{}
	for _, d := range defs {
		if !d.VisibleTo(ctx) {
			hidden[d.Key] = true
		}
	}
	hides := func(key string) bool {
		_, readers, gone := goneRef(key)
		if !gone {
			return hidden[key]
		}
		return readers != "*" && (readers == "" || !slices.ContainsFunc(strings.Split(readers, ","), w.CanSee))
	}
	ids := make([]int64, 0, len(entries))
	for _, e := range entries {
		if e.Kind == "event" {
			ids = append(ids, e.ID)
		}
	}
	events, err := blockerRepo{s.DB}.events(ctx, ids)
	if err != nil {
		return nil, err
	}
	drop := map[int64]bool{}
	for _, e := range events {
		if e.key != "ev.cf" && e.key != "ev.cf_text" && e.key != i18n.EvJoinKey {
			continue
		}
		args, err := unmarshalArgs(e.args)
		drop[e.id] = err != nil || namesField(i18n.M{Key: e.key, Args: args}, hides)
	}
	return slices.DeleteFunc(slices.Clone(entries), func(e Entry) bool { return drop[e.ID] }), nil
}

// the key of the field is the last argument of both events
func namesField(m i18n.M, hides func(string) bool) bool {
	switch m.Key {
	case "ev.cf", "ev.cf_text":
		if len(m.Args) == 0 {
			return true
		}
		key, ok := m.Args[len(m.Args)-1].(string)
		return !ok || hides(key)
	case i18n.EvJoinKey:
		return slices.ContainsFunc(m.Args, func(a any) bool { sub, ok := a.(i18n.M); return ok && namesField(sub, hides) })
	}
	return false
}
