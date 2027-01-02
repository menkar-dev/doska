package jql

import (
	"context"
	"slices"
	"strings"
	"unicode"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// A new label is offered only as an explicit "+ create label": a word never becomes a label silently.

// pos is in characters, below 0 means the end.
// projects are those of the issues the command is for, when the caller knows them.
func (g *Suggester) CommandSuggest(ctx context.Context, q string, pos int, projects ...string) (*Suggestion, error) {
	if len(q) > CmdMax {
		return nil, i18n.Invalid("err.cmd.too_long", CmdMax)
	}
	rs := []rune(q)
	if pos < 0 || pos > len(rs) {
		pos = len(rs)
	}
	res := &Suggestion{Query: q, Pos: pos, Items: []SuggestItem{}}
	refs, err := g.loadCmdRefs(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(q) != "" {
		if _, err := g.parseCommandWith(ctx, refs, q, ""); err != nil {
			ce, ok := err.(*CommandError)
			if !ok {
				if i18n.ErrCode(err) == 500 {
					return nil, err
				}
				res.Error = suggestErr(0, err)
			} else {
				res.Error = &SuggestError{Pos: ce.Offset + 1, Message: ce.Message, Key: ce.Key, Args: ce.Args}
			}
		}
	}

	// offered are the fields one of the projects has; the check above still knows the others
	if len(projects) > 0 {
		refs.custom = slices.DeleteFunc(slices.Clone(refs.custom), func(d issue.FieldDef) bool { return !slices.ContainsFunc(projects, d.In) })
	}

	toks := scanCommand(rs)
	// while the cursor is inside it or right after it
	var cur *cmdTok
	for i := range toks {
		t := toks[i]
		if t.start < pos && (pos < t.end || (!t.quoted && pos == t.end) || (t.open && pos <= t.end)) {
			cur = &toks[i]
		}
	}
	limit, from, to, prefix := pos, pos, pos, ""
	if cur != nil {
		limit, from, to = cur.start, cur.start, cur.end
		if cur.quoted {
			prefix = string(rs[cur.start+1 : pos])
		} else {
			prefix = string(rs[cur.start:pos])
		}
	}
	var before []cmdTok
	for _, t := range toks {
		if t.end <= limit {
			before = append(before, t)
		}
	}

	var word *CmdWord
	i := 0
	for i < len(before) {
		if word == nil {
			w := refs.word(before[i])
			if w == nil {
				res.Context = "none"
				return res, nil
			}
			word = w
			i++
			continue
		}
		vals := refs.values(word)
		if n, _ := matchValue(before, i, vals); n > 0 {
			i += n
			word = nil
			continue
		}
		if word.free || word.isNumber(before[i].s) {
			i++
			word = nil
			continue
		}
		break // the value is not typed in full
	}

	var items []SuggestItem
	if word == nil {
		res.Context = "word"
		for _, w := range CmdWords {
			items = append(items, SuggestItem{Text: w.Name, Insert: w.Name + " ", Kind: "field", Hint: w.Hint})
		}
		for _, d := range refs.custom {
			insert := QuoteJQL(d.Name)
			if CmdWordOf(d.Name) != nil {
				insert = d.Key // the name reads as the system word
			}
			items = append(items, SuggestItem{Text: d.Name, Insert: insert + " ", Kind: "field", Hint: d.Key, Named: true, alt: d.Key})
		}
	} else {
		res.Context = "value"
		res.Field = word.Name
		if i < len(before) { // the start of a multi-word value is part of the prefix
			parts := make([]string, 0, len(before)-i+1)
			for _, t := range before[i:] {
				parts = append(parts, t.s)
			}
			from = before[i].start
			prefix = strings.Join(parts, " ") + " " + prefix
			if cur == nil {
				prefix = strings.Join(parts, " ") + " "
			}
		}
		for _, v := range refs.values(word) {
			it := SuggestItem{Text: v.text, Insert: v.text + " ", Kind: "value", Category: v.category,
				Count: v.count, Hint: v.hint, Color: v.color, Named: v.named}
			if v.category == "assignee" && len(v.accept) > 1 {
				it.alt = v.accept[1]
			}
			items = append(items, it)
		}
	}
	res.Prefix = prefix
	res.Items = finishSuggest(items, prefix, rs, from, to, sPos{})

	// one place is reserved for it
	if word != nil && word.custom == nil && word.Name == "tag" {
		if tags := issue.NormTags([]string{strings.TrimSpace(prefix)}); len(tags) == 1 && !strings.ContainsFunc(prefix, unicode.IsSpace) {
			exists := false
			for _, l := range refs.labels {
				if l.text == tags[0] {
					exists = true
				}
			}
			if !exists && len([]rune(tags[0])) <= 60 {
				if len(res.Items) >= SuggestMax {
					res.Items = res.Items[:SuggestMax-1]
				}
				it := SuggestItem{Text: "+ create label «" + tags[0] + "»", Insert: tags[0] + " ", Kind: "create", Category: "label",
					Hint: "send create_labels=true", From: from, To: to}
				spaceItem(&it, rs)
				res.Items = append(res.Items, it)
			}
		}
	}
	return res, nil
}
