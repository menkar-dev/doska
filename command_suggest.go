package main

import (
	"context"
	"strings"
	"unicode"
)

// Подсказка команды (DOSKA-71): GET /api/command/suggest?q=&pos= — устроена как подсказка JQL
// (jql_suggest.go): та же форма ответа Suggestion, те же From/To/Insert, тот же потолок suggestMax,
// те же позиции в символах с нуля (error.pos — с единицы).
//
// Context: word — ждём слово команды (state, sprint…); value — ждём значение слова Field; none — разбор
// сломан и подсказывать нечего. Новую метку подсказка предлагает только явным пунктом
// «+ create label «u»» (Kind create): набранное слово молча в метку не превращается, а команда
// уходит с create_labels=true лишь тогда, когда клиент это выбрал.

// CommandSuggest — подсказки к команде q на позиции pos (в символах; <0 — в конце).
func (s *Store) CommandSuggest(ctx context.Context, q string, pos int) (*Suggestion, error) {
	if len(q) > cmdMax {
		return nil, invalid("command is longer than %d bytes", cmdMax)
	}
	rs := []rune(q)
	if pos < 0 || pos > len(rs) {
		pos = len(rs)
	}
	res := &Suggestion{Query: q, Pos: pos, Items: []SuggestItem{}}
	refs, err := s.loadCmdRefs(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(q) != "" {
		if _, err := s.parseCommandWith(ctx, refs, q, ""); err != nil {
			ce, ok := err.(*CommandError)
			if !ok {
				if errCode(err) == 500 {
					return nil, err
				}
				res.Error = &SuggestError{Message: err.Error()}
			} else {
				res.Error = &SuggestError{Pos: ce.Offset + 1, Message: ce.Message}
			}
		}
	}

	toks := scanCommand(rs)
	// Слово под курсором — пока курсор в нём или сразу за ним.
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

	// Разбор до курсора: слово → значение → слово…
	var word *cmdWord
	i := 0
	for i < len(before) {
		if word == nil {
			w := cmdWordOf(before[i].s)
			if w == nil || before[i].quoted {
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
		break // значение набрано не до конца
	}

	var items []SuggestItem
	if word == nil {
		res.Context = "word"
		for _, w := range cmdWords {
			items = append(items, SuggestItem{Text: w.name, Insert: w.name + " ", Kind: "field", Hint: w.hint})
		}
	} else {
		res.Context = "value"
		res.Field = word.name
		if i < len(before) { // начало значения из нескольких слов — часть префикса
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
			items = append(items, SuggestItem{Text: v.text, Insert: v.text + " ", Kind: "value", Category: v.category,
				Count: v.count, Hint: v.hint, Color: v.color})
		}
	}
	res.Prefix = prefix
	res.Items = finishSuggest(items, prefix, rs, from, to, sPos{})

	// Новая метка — отдельным пунктом в конце, место ему оставлено.
	if word != nil && word.name == "tag" {
		if tags := normTags([]string{strings.TrimSpace(prefix)}); len(tags) == 1 && !strings.ContainsFunc(prefix, unicode.IsSpace) {
			exists := false
			for _, l := range refs.labels {
				if l.text == tags[0] {
					exists = true
				}
			}
			if !exists && len([]rune(tags[0])) <= 60 {
				if len(res.Items) >= suggestMax {
					res.Items = res.Items[:suggestMax-1]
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
