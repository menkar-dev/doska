package store

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// Ссылки, чьи задачи читающий видит; renamed — названные прежним ключом, по нынешнему: прежний может нести префикс скрытого проекта.
func (h *hiddenView) seenRefs(ctx context.Context, tokens []string) (seen map[string]issue.BlockerName, renamed map[string]string, err error) {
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
		return nil, nil, err
	}
	for _, id := range old {
		ids = append(ids, id)
	}
	tasks, err := repo.tasks(ctx, ids, prefixes, seqs)
	if err != nil {
		return nil, nil, err
	}
	seen, renamed = map[string]issue.BlockerName{}, map[string]string{}
	for _, tok := range tokens {
		if n, ok := strings.CutPrefix(tok, "#"); ok {
			id, _ := strconv.ParseInt(n, 10, 64)
			if b, ok := tasks.byID[id]; ok {
				seen[tok] = b
			}
			continue
		}
		key := strings.ToUpper(NormKeyRef(tok))
		b, ok := tasks.byKey[key]
		if !ok {
			if b, ok = tasks.byID[old[key]]; ok {
				renamed[tok], _, _ = strings.Cut(b.Label, " ")
			}
		}
		if ok {
			seen[tok] = b
		}
	}
	return seen, renamed, nil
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
	seen, renamed, err := h.seenRefs(ctx, slices.Compact(tokens))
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
		} else {
			e = relabelled(lang, e, note.Refs(), renamed)
		}
		out[e.ID] = e
	}
	return out, nil
}

// Прежние ключи в записи заменяются нынешними, остальное остаётся как записано.
func relabelled(lang string, e Entry, refs []string, renamed map[string]string) Entry {
	for _, ref := range refs {
		now, ok := renamed[ref]
		if !ok {
			continue
		}
		re := regexp.MustCompile(regexp.QuoteMeta(ref) + `\b`)
		e.Text = re.ReplaceAllString(e.Text, now)
		if e.Ev == nil {
			continue
		}
		args := slices.Clone(e.Ev.Args)
		for i, a := range args {
			if s, ok := a.(string); ok {
				args[i] = re.ReplaceAllString(s, now)
			}
		}
		m := i18n.M{Key: e.Ev.Key, Args: args}
		e.Ev, e.Text, e.Changes = &m, m.Text(lang), evChanges(lang, m)
	}
	return e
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
