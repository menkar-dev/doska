package store

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Ссылки, чьи задачи читающий видит.
func (h *hiddenView) seenRefs(ctx context.Context, tokens []string) (map[string]issue.BlockerName, error) {
	var ids, seqs []int64
	var prefixes, keys []string
	for _, tok := range tokens {
		if n, ok := strings.CutPrefix(tok, "#"); ok {
			if id, err := strconv.ParseInt(n, 10, 64); err == nil {
				ids = append(ids, id)
			}
			continue
		}
		pfx, n, _ := strings.Cut(strings.ToUpper(NormKeyRef(tok)), "-")
		if seq, err := strconv.ParseInt(n, 10, 64); err == nil {
			prefixes, seqs = append(prefixes, pfx), append(seqs, seq)
			keys = append(keys, pfx+"-"+strconv.FormatInt(seq, 10))
		}
	}
	repo := blockerRepo{h.s.DB}
	old, err := repo.oldKeys(ctx, keys)
	if err != nil {
		return nil, err
	}
	for _, id := range old {
		ids = append(ids, id)
	}
	tasks, err := repo.tasks(ctx, ids, prefixes, seqs)
	if err != nil {
		return nil, err
	}
	out := map[string]issue.BlockerName{}
	for _, tok := range tokens {
		if n, ok := strings.CutPrefix(tok, "#"); ok {
			id, _ := strconv.ParseInt(n, 10, 64)
			if b, ok := tasks.byID[id]; ok {
				out[tok] = b
			}
			continue
		}
		key := strings.ToUpper(NormKeyRef(tok))
		b, ok := tasks.byKey[key]
		if !ok {
			b, ok = tasks.byID[old[key]]
		}
		// прежний ключ может нести префикс скрытого проекта
		if pfx, _, _ := strings.Cut(key, "-"); ok && h.pref[pfx] {
			out[tok] = b
		}
	}
	return out, nil
}

// blockerEntries отдаёт записи о блокерах такими, какими их видит читающий, по id записи.
func (h *hiddenView) blockerEntries(ctx context.Context, entries []Entry) (map[int64]Entry, error) {
	var ids []int64
	for _, e := range entries {
		if e.Kind == "event" {
			ids = append(ids, e.ID)
		}
	}
	events, err := blockerRepo{h.s.DB}.events(ctx, ids)
	if err != nil {
		return nil, err
	}
	notes := map[int64]issue.BlockerNote{}
	var tokens []string
	for _, e := range events {
		note, ok := blockerNote(e)
		if ok {
			notes[e.id] = note
			tokens = append(tokens, note.Refs()...)
		}
	}
	slices.Sort(tokens)
	seen, err := h.seenRefs(ctx, slices.Compact(tokens))
	if err != nil {
		return nil, err
	}
	lang := i18n.LangOfCtx(ctx)
	out := map[int64]Entry{}
	for _, e := range entries {
		note, ok := notes[e.ID]
		if !ok || e.Kind != "event" {
			continue
		}
		if m, changed := note.Redacted(lang, seen); changed {
			e.Ev, e.Text, e.Changes = &m, m.Text(lang), evChanges(lang, m)
		}
		out[e.ID] = e
	}
	return out, nil
}

func blockerNote(e storedEvent) (issue.BlockerNote, bool) {
	switch {
	case e.key == "":
		return issue.BlockerNoteText(e.text)
	case !issue.IsBlockerEvent(e.key):
		return issue.BlockerNote{}, false
	}
	args, _ := unmarshalArgs(e.args)
	return issue.BlockerNoteArgs(e.key, args), true
}
