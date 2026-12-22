package issue

import (
	"context"
	"regexp"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/workflow"
)

// Побочные эффекты записи — журнал, упоминания, блокеры, уведомления — выпускаются сценариями
// событиями; обработчики пишут их в той же единице работы и в том порядке, в каком они выпущены.
// Хранилище только пишет записи (Ports) и не решает, какие они; Sink — шов, за которым позже
// встанет журнал task_events.

// Sink принимает события внутри единицы работы; отказ обработчика откатывает её целиком.
type Sink interface {
	Emit(ctx context.Context, e Event) error
}

// Event — событие-эффект.
type Event interface{ event() }

// EntryAppended — запись в журнал задачи: событие Event или комментарий Comment (непустой текст).
// Комментарий будит упомянутых в нём. Touch сдвигает updated_at задачи до записи. ID заполняет обработчик.
type EntryAppended struct {
	Task    int64
	Author  string
	Event   i18n.M
	Comment string
	Touch   bool
	ID      int64
}

// Mentioned — текст записи Entry задачи Task, в котором упомянуты люди; Prev — прежний текст
// (при правке): уже упомянутых он не будит снова.
type Mentioned struct {
	Task, Entry int64
	Author      string
	Text, Prev  string
}

// BlockerStateChanged — блокер закрылся (Closed) или открылся снова: зависимым задачам пишется
// событие, а исполнителя последней разблокированной будят.
type BlockerStateChanged struct {
	Blocker int64
	Closed  bool
	Author  string
}

// WatchNotify — уведомить исполнителя задачи о её последней записи журнала.
type WatchNotify struct {
	Task   int64
	Author string
}

func (*EntryAppended) event()       {}
func (*Mentioned) event()           {}
func (*BlockerStateChanged) event() {}
func (*WatchNotify) event()         {}

// Dependent — задача, которую блокирует блокер, с категорией её статуса и признаком архивного проекта.
type Dependent struct {
	ID       int64
	Category string
	Archived bool
}

// Ports — записи и чтения, которыми обработчики пользуются; решений в них нет.
type Ports interface {
	// Журнал.
	AppendEvent(ctx context.Context, task int64, author string, e i18n.M) (int64, error)
	AppendComment(ctx context.Context, task int64, author, text string) (int64, error)
	TouchTask(ctx context.Context, task int64) error
	// Уведомления. Seen — имя известно: действующий пользователь доски или след на ней (наблюдатель, автор, исполнитель).
	Seen(ctx context.Context, who string) (bool, error)
	NotifyMention(ctx context.Context, who string, task, entry int64) error
	NotifyWatch(ctx context.Context, who string, task, entry int64) error
	// WatchTarget — исполнитель задачи и номер её последней записи журнала (0 — записей нет).
	WatchTarget(ctx context.Context, task int64) (assignee string, entry int64, err error)
	// Блокеры.
	Dependents(ctx context.Context, blocker int64) ([]Dependent, error)
	OpenBlockers(ctx context.Context, task int64) ([]int64, error)
	BlockerFacts(ctx context.Context, blocker int64) BlockerFacts
}

// BlockerFacts — то, что событие о блокере говорит о нём: названия читаются, когда они нужны.
type BlockerFacts interface {
	State(ctx context.Context) (St, error)
	Name(ctx context.Context) string
	Label(ctx context.Context) string
	Labels(ctx context.Context, ids []int64) string
}

// Effects — обработчики событий над Ports.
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

// BlockedDependents — зависимые, которым пишется событие: открытые и не из архивного проекта
// (архивные задачи только для чтения). Порядок — как у хранилища.
func BlockedDependents(deps []Dependent) []int64 {
	var out []int64
	for _, d := range deps {
		if !d.Archived && !workflow.IsClosed(d.Category) {
			out = append(out, d.ID)
		}
	}
	return out
}

// BlockerEntry — запись зависимой задаче при закрытии или повторном открытии блокера и нужно ли
// будить её исполнителя: будят, только когда закрыт последний из открытых блокеров (open — открытые
// блокеры зависимой после изменения).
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

// serviceNames — служебные подписи, не адресаты и не наблюдатели.
var serviceNames = map[string]bool{"api": true, "неизвестно": true}

// IsServiceName — служебная подпись: её не будят и за задачей она не следит.
func IsServiceName(who string) bool { return serviceNames[who] }

// WakesAssignee — стоит ли уведомлять исполнителя о записи entry автора author: не себя, не служебное
// имя, и запись есть.
func WakesAssignee(assignee, author string, entry int64) bool {
	return assignee != "" && assignee != author && !IsServiceName(assignee) && entry != 0
}

// mentionRe — @имя: буквы, цифры, «.», «_», «-»; перед @ не буква и не цифра
// (почта user@host — не упоминание).
var mentionRe = regexp.MustCompile(`(?:^|[^\pL\pN_.@/-])@([\pL\pN][\pL\pN._-]{0,63})`)

const mentionMax = 20

// Mentions — упомянутые в тексте имена (нормализованные, без повторов).
// Блоки кода и `код` не считаются.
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

// stripCode убирает ```блоки``` и `код`: @ внутри них — не упоминание.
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
