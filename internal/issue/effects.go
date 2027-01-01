package issue

import (
	"context"
	"regexp"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// A failing handler rolls back the whole unit of work.

type Sink interface {
	Emit(ctx context.Context, e Event) error
}

type Event interface{ event() }

// A comment wakes the mentioned. Touch moves updated_at of the issue before the write. The handler sets ID.
type EntryAppended struct {
	Task    int64
	Author  string
	Event   i18n.M
	Comment string
	Touch   bool
	ID      int64
}

// Prev is the text before an edit, so those already mentioned are not woken again.
type Mentioned struct {
	Task, Entry int64
	Author      string
	Text, Prev  string
}

// The assignee is woken only by the last blocker that frees the issue.
type BlockerStateChanged struct {
	Blocker int64
	Closed  bool
	Author  string
}

type WatchNotify struct {
	Task   int64
	Author string
}

func (*EntryAppended) event()       {}
func (*Mentioned) event()           {}
func (*BlockerStateChanged) event() {}
func (*WatchNotify) event()         {}

type Dependent struct {
	ID       int64
	Category string
	Archived bool
}

type Ports interface {
	AppendEvent(ctx context.Context, task int64, author string, e i18n.M) (int64, error)
	AppendComment(ctx context.Context, task int64, author, text string) (int64, error)
	TouchTask(ctx context.Context, task int64) error
	// The name belongs to a user that has acted or has left a trace on the board.
	Seen(ctx context.Context, who string) (bool, error)
	NotifyMention(ctx context.Context, who string, task, entry int64) error
	NotifyWatch(ctx context.Context, who string, task, entry int64) error
	// entry 0: no entries.
	WatchTarget(ctx context.Context, task int64) (assignee string, entry int64, err error)
	Dependents(ctx context.Context, blocker int64) ([]Dependent, error)
	OpenBlockers(ctx context.Context, task int64) ([]int64, error)
	BlockerFacts(ctx context.Context, blocker int64) BlockerFacts
}

type BlockerFacts interface {
	State(ctx context.Context) (St, error)
	Name(ctx context.Context) string
	Label(ctx context.Context) string
	Labels(ctx context.Context, ids []int64) string
}

type Effects struct{ p Ports }

func NewEffects(p Ports) *Effects { return &Effects{p} }

func (e *Effects) Emit(ctx context.Context, ev Event) error {
	switch x := ev.(type) {
	case *EntryAppended:
		return e.entry(ctx, x)
	case *Mentioned:
		return e.mention(ctx, x)
	case *BlockerStateChanged:
		return e.blocker(ctx, x)
	case *WatchNotify:
		return e.watch(ctx, x)
	}
	panic("issue: неизвестное событие-эффект")
}

func (e *Effects) entry(ctx context.Context, a *EntryAppended) error {
	if a.Touch {
		if err := e.p.TouchTask(ctx, a.Task); err != nil {
			return err
		}
	}
	var err error
	if a.Comment == "" {
		a.ID, err = e.p.AppendEvent(ctx, a.Task, a.Author, a.Event)
		return err
	}
	if a.ID, err = e.p.AppendComment(ctx, a.Task, a.Author, a.Comment); err != nil {
		return err
	}
	return e.mention(ctx, &Mentioned{Task: a.Task, Entry: a.ID, Author: a.Author, Text: a.Comment})
}

func (e *Effects) mention(ctx context.Context, m *Mentioned) error {
	was := map[string]bool{}
	for _, w := range Mentions(m.Prev) {
		was[w] = true
	}
	for _, who := range Mentions(m.Text) {
		if who == m.Author || was[who] {
			continue
		}
		known := who == Owner()
		if !known && !IsServiceName(who) {
			var err error
			if known, err = e.p.Seen(ctx, who); err != nil {
				return err
			}
		}
		if !known {
			continue
		}
		if err := e.p.NotifyMention(ctx, who, m.Task, m.Entry); err != nil {
			return err
		}
	}
	return nil
}

func (e *Effects) watch(ctx context.Context, w *WatchNotify) error {
	assignee, entry, err := e.p.WatchTarget(ctx, w.Task)
	if err != nil {
		return err
	}
	if !WakesAssignee(assignee, w.Author, entry) {
		return nil
	}
	return e.p.NotifyWatch(ctx, assignee, w.Task, entry)
}

func (e *Effects) blocker(ctx context.Context, b *BlockerStateChanged) error {
	deps, err := e.p.Dependents(ctx, b.Blocker)
	if err != nil {
		return err
	}
	facts := e.p.BlockerFacts(ctx, b.Blocker)
	for _, id := range BlockedDependents(deps) {
		open, err := e.p.OpenBlockers(ctx, id)
		if err != nil {
			return err
		}
		msg, wake, err := BlockerEntry(ctx, b.Closed, open, facts)
		if err != nil {
			return err
		}
		if err := e.entry(ctx, &EntryAppended{Task: id, Author: b.Author, Event: msg, Touch: true}); err != nil {
			return err
		}
		if wake {
			if err := e.watch(ctx, &WatchNotify{Task: id, Author: b.Author}); err != nil {
				return err
			}
		}
	}
	return nil
}

// Archived issues are read-only, so they are left out.
func BlockedDependents(deps []Dependent) []int64 {
	var out []int64
	for _, d := range deps {
		if !d.Archived && !workflow.IsClosed(d.Category) {
			out = append(out, d.ID)
		}
	}
	return out
}

// Wakes only when the last open blocker closes; open holds the blockers of the dependent after the change.
func BlockerEntry(ctx context.Context, closed bool, open []int64, f BlockerFacts) (i18n.M, bool, error) {
	switch {
	case closed && len(open) == 0:
		st, err := f.State(ctx)
		if err != nil {
			return i18n.M{}, false, err
		}
		return Ev("ev.unblocked", f.Name(ctx), st), true, nil
	case closed:
		return Ev("ev.blocker_closed", f.Label(ctx), f.Labels(ctx, open)), false, nil
	}
	return Ev("ev.blocker_reopened", f.Label(ctx)), false, nil
}

var serviceNames = map[string]bool{"api": true, "неизвестно": true}

func IsServiceName(who string) bool { return serviceNames[who] }

// Never the author and never a service name.
func WakesAssignee(assignee, author string, entry int64) bool {
	return assignee != "" && assignee != author && !IsServiceName(assignee) && entry != 0
}

// An address like user@host is not a mention.
var mentionRe = regexp.MustCompile(`(?:^|[^\pL\pN_.@/-])@([\pL\pN][\pL\pN._-]{0,63})`)

const mentionMax = 20

func Mentions(text string) []string {
	text = stripCode(text)
	seen := map[string]bool{}
	var out []string
	for _, m := range mentionRe.FindAllStringSubmatch(text, -1) {
		who := NormAssignee(strings.TrimRight(m[1], "._-"))
		if who == "" || seen[who] {
			continue
		}
		seen[who] = true
		out = append(out, who)
		if len(out) == mentionMax {
			break
		}
	}
	return out
}

func stripCode(s string) string {
	var b strings.Builder
	inFence := false
	for _, line := range strings.SplitAfter(s, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			inFence = !inFence
			b.WriteString("\n")
			continue
		}
		if inFence {
			b.WriteString("\n")
			continue
		}
		parts := strings.Split(line, "`")
		for i, p := range parts {
			if i%2 == 0 {
				b.WriteString(p)
			} else {
				b.WriteString(" ")
			}
		}
	}
	return b.String()
}
