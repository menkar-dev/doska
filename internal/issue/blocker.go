package issue

import (
	"regexp"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Записи о блокерах называют задачи ссылками (ключ или #номер) в начале каждой подписи:
// в аргументах события, а у записей без ключа каталога — в самом тексте.

const refToken = `(?:[A-Za-z][A-Za-z0-9]*-\d+|#\d+)`

var (
	refHeadRe = regexp.MustCompile(`^(` + refToken + `)(?: |$)`)
	refItemRe = regexp.MustCompile(`(` + refToken + `)(?: «|, |$)`)

	textClosedRe    = regexp.MustCompile(`(?s)^Блокер (` + refToken + `)(?: «.*?»)? закрыт; ещё открыты: (.*)$`)
	textReopenedRe  = regexp.MustCompile(`(?s)^Блокер (` + refToken + `)(?: «.*»)? снова открыт$`)
	textLastRe      = regexp.MustCompile(`(?s)^Блокеров не осталось: последний, (` + refToken + `)(?: «.*»)?, закрыт\.`)
	textUnblockedRe = regexp.MustCompile(`(?s)^Unblocked: (` + refToken + `) `)
)

const (
	evUnblocked       = "ev.unblocked"
	evBlockerClosed   = "ev.blocker_closed"
	evBlockerReopened = "ev.blocker_reopened"
)

type BlockerNote struct {
	Kind string
	Head string   // пусто — не разобрали: считается невидимой
	Open []string // только у «блокер закрыт»
}

// BlockerName — задача ссылки, которую читающий видит.
type BlockerName struct {
	ID    int64
	Label string
}

func IsBlockerEvent(key string) bool {
	return key == evUnblocked || key == evBlockerClosed || key == evBlockerReopened
}

// key — из IsBlockerEvent; args, не разобранные в подписи, дают запись без ссылок.
func BlockerNoteArgs(key string, args []any) BlockerNote {
	n := BlockerNote{Kind: key}
	if len(args) == 0 {
		return n
	}
	first, _ := args[0].(string)
	if m := refHeadRe.FindStringSubmatch(first); m != nil {
		n.Head = m[1]
	}
	if key == evBlockerClosed && len(args) > 1 {
		list, _ := args[1].(string)
		n.Open = refItems(list)
	}
	return n
}

// Запись без ключа каталога: узнаётся по тексту, каким её тогда писали.
func BlockerNoteText(text string) (BlockerNote, bool) {
	if m := textClosedRe.FindStringSubmatch(text); m != nil {
		return BlockerNote{Kind: evBlockerClosed, Head: m[1], Open: refItems(m[2])}, true
	}
	for _, p := range []struct {
		re   *regexp.Regexp
		kind string
	}{{textReopenedRe, evBlockerReopened}, {textLastRe, evUnblocked}, {textUnblockedRe, evUnblocked}} {
		if m := p.re.FindStringSubmatch(text); m != nil {
			return BlockerNote{Kind: p.kind, Head: m[1]}, true
		}
	}
	return BlockerNote{}, false
}

func refItems(list string) []string {
	var out []string
	for _, m := range refItemRe.FindAllStringSubmatch(list, -1) {
		out = append(out, m[1])
	}
	return out
}

func (n BlockerNote) Refs() []string {
	if n.Head == "" {
		return n.Open
	}
	return append([]string{n.Head}, n.Open...)
}

// Redacted — чем заменить запись читающему, видящему только seen; false — все названные задачи ему видны.
func (n BlockerNote) Redacted(lang string, seen map[string]BlockerName) (i18n.M, bool) {
	head, headSeen := seen[n.Head]
	var open []string
	listed := map[int64]bool{}
	hidden := n.Kind == evBlockerClosed && len(n.Open) == 0
	for _, ref := range n.Open {
		b, ok := seen[ref]
		switch {
		case !ok:
			hidden = true
		case !listed[b.ID]:
			listed[b.ID] = true
			open = append(open, b.Label)
		}
	}
	if headSeen && !hidden {
		return i18n.M{}, false
	}
	if hidden {
		open = append(open, i18n.Tr(lang, "ev.blockers_hidden"))
	}
	switch {
	case n.Kind == evBlockerClosed && !headSeen:
		return Ev("ev.blocker_closed_hidden", strings.Join(open, ", ")), true
	case n.Kind == evBlockerClosed:
		return Ev(evBlockerClosed, head.Label, strings.Join(open, ", ")), true
	case n.Kind == evBlockerReopened:
		return Ev("ev.blocker_reopened_hidden"), true
	}
	return Ev("ev.unblocked_hidden"), true
}
