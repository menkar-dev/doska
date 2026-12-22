package issue

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// fakePorts — записи эффектов в памяти: правила блокеров и упоминаний идут без базы.
type fakePorts struct {
	log       []string
	deps      []Dependent
	open      map[int64][]int64
	assignee  map[int64]string
	lastEntry map[int64]int64
	seen      map[string]bool
	failOn    string
	nextID    int64
}

func (f *fakePorts) rec(s string) error {
	f.log = append(f.log, s)
	if f.failOn != "" && strings.HasPrefix(s, f.failOn) {
		return errors.New("отказ записи")
	}
	return nil
}

func (f *fakePorts) AppendEvent(ctx context.Context, task int64, author string, e i18n.M) (int64, error) {
	f.nextID++
	return f.nextID, f.rec(fmt.Sprintf("event %d %s %s", task, author, e.Key))
}

func (f *fakePorts) AppendComment(ctx context.Context, task int64, author, text string) (int64, error) {
	f.nextID++
	return f.nextID, f.rec(fmt.Sprintf("comment %d %s", task, author))
}

func (f *fakePorts) TouchTask(ctx context.Context, task int64) error {
	return f.rec(fmt.Sprintf("touch %d", task))
}

func (f *fakePorts) Seen(ctx context.Context, who string) (bool, error) { return f.seen[who], nil }

func (f *fakePorts) NotifyMention(ctx context.Context, who string, task, entry int64) error {
	return f.rec(fmt.Sprintf("mention %s %d %d", who, task, entry))
}

func (f *fakePorts) NotifyWatch(ctx context.Context, who string, task, entry int64) error {
	return f.rec(fmt.Sprintf("watch %s %d %d", who, task, entry))
}

func (f *fakePorts) WatchTarget(ctx context.Context, task int64) (string, int64, error) {
	return f.assignee[task], f.lastEntry[task], nil
}

func (f *fakePorts) Dependents(context.Context, int64) ([]Dependent, error) { return f.deps, nil }
func (f *fakePorts) OpenBlockers(ctx context.Context, task int64) ([]int64, error) {
	return f.open[task], nil
}
func (f *fakePorts) BlockerFacts(context.Context, int64) BlockerFacts { return fakeFacts{} }

type fakeFacts struct{}

func (fakeFacts) State(context.Context) (St, error)            { return St{WF: 1, Key: "done", Lab: "Done"}, nil }
func (fakeFacts) Name(context.Context) string                  { return "T-1 Блокер" }
func (fakeFacts) Label(context.Context) string                 { return "T-1 «Блокер»" }
func (fakeFacts) Labels(_ context.Context, ids []int64) string { return fmt.Sprint(ids) }

func wantLog(t *testing.T, f *fakePorts, want ...string) {
	t.Helper()
	if !slices.Equal(f.log, want) {
		t.Fatalf("записи %q, ждали %q", f.log, want)
	}
}

func TestBlockerLastClosedUnblocksAndWakes(t *testing.T) {
	f := &fakePorts{deps: []Dependent{{ID: 5, Category: "active"}}, assignee: map[int64]string{5: "claude-qa"}, lastEntry: map[int64]int64{5: 9}}
	if err := NewEffects(f).Emit(context.Background(), &BlockerStateChanged{Blocker: 1, Closed: true, Author: "claude-dev"}); err != nil {
		t.Fatal(err)
	}
	wantLog(t, f, "touch 5", "event 5 claude-dev ev.unblocked", "watch claude-qa 5 9")
}

func TestBlockerOneOfTwoClosedOnlyLogs(t *testing.T) {
	f := &fakePorts{deps: []Dependent{{ID: 5, Category: "backlog"}}, open: map[int64][]int64{5: {7}}, assignee: map[int64]string{5: "claude-qa"}, lastEntry: map[int64]int64{5: 9}}
	if err := NewEffects(f).Emit(context.Background(), &BlockerStateChanged{Blocker: 1, Closed: true, Author: "claude-dev"}); err != nil {
		t.Fatal(err)
	}
	wantLog(t, f, "touch 5", "event 5 claude-dev ev.blocker_closed")
}

func TestBlockerReopenedNeverWakes(t *testing.T) {
	f := &fakePorts{deps: []Dependent{{ID: 5, Category: "active"}}, open: map[int64][]int64{5: {1}}, assignee: map[int64]string{5: "claude-qa"}, lastEntry: map[int64]int64{5: 9}}
	if err := NewEffects(f).Emit(context.Background(), &BlockerStateChanged{Blocker: 1, Closed: false, Author: "claude-dev"}); err != nil {
		t.Fatal(err)
	}
	wantLog(t, f, "touch 5", "event 5 claude-dev ev.blocker_reopened")
}

func TestBlockerSkipsArchivedAndClosedDependents(t *testing.T) {
	f := &fakePorts{deps: []Dependent{
		{ID: 2, Category: "active", Archived: true}, {ID: 3, Category: "done"}, {ID: 4, Category: "cancelled"}, {ID: 6, Category: "waiting"},
	}}
	if err := NewEffects(f).Emit(context.Background(), &BlockerStateChanged{Blocker: 1, Closed: true, Author: "claude-dev"}); err != nil {
		t.Fatal(err)
	}
	wantLog(t, f, "touch 6", "event 6 claude-dev ev.unblocked")

	f = &fakePorts{deps: []Dependent{{ID: 2, Category: "active", Archived: true}}}
	if err := NewEffects(f).Emit(context.Background(), &BlockerStateChanged{Blocker: 1, Closed: false, Author: "a"}); err != nil {
		t.Fatal(err)
	}
	wantLog(t, f)
}

func TestBlockerFailureStopsFurtherWrites(t *testing.T) {
	f := &fakePorts{deps: []Dependent{{ID: 5, Category: "active"}, {ID: 6, Category: "active"}}, failOn: "event 5"}
	if err := NewEffects(f).Emit(context.Background(), &BlockerStateChanged{Blocker: 1, Closed: true, Author: "claude-dev"}); err == nil {
		t.Fatal("отказ записи не дошёл до вызывающего: единица работы не откатится")
	}
	wantLog(t, f, "touch 5", "event 5 claude-dev ev.unblocked")
}

func TestWakesAssignee(t *testing.T) {
	cases := []struct {
		assignee, author string
		entry            int64
		want             bool
	}{
		{"claude-qa", "claude-dev", 3, true},
		{"", "claude-dev", 3, false},
		{"claude-dev", "claude-dev", 3, false},
		{"api", "claude-dev", 3, false},
		{"неизвестно", "claude-dev", 3, false},
		{"claude-qa", "claude-dev", 0, false},
	}
	for _, c := range cases {
		if got := WakesAssignee(c.assignee, c.author, c.entry); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestMentionedSkipsAuthorPrevAndUnknown(t *testing.T) {
	f := &fakePorts{seen: map[string]bool{"claude-qa": true, "claude-ba": true, "claude-dev": true, "api": true}}
	err := NewEffects(f).Emit(context.Background(), &Mentioned{Task: 4, Entry: 8, Author: "claude-dev",
		Text: "@claude-qa @claude-ba @claude-dev @ghost @api @owner", Prev: "@claude-ba"})
	if err != nil {
		t.Fatal(err)
	}
	wantLog(t, f, "mention claude-qa 4 8", "mention "+Owner()+" 4 8")
}

func TestCommentAppendedWakesMentionedWithItsEntry(t *testing.T) {
	f := &fakePorts{seen: map[string]bool{"claude-qa": true}}
	c := &EntryAppended{Task: 3, Author: "claude-dev", Comment: "см. @claude-qa"}
	if err := NewEffects(f).Emit(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if c.ID == 0 {
		t.Fatal("номер записи не заполнен")
	}
	wantLog(t, f, "comment 3 claude-dev", fmt.Sprintf("mention claude-qa 3 %d", c.ID))
}

func TestEntryTouchComesBeforeWrite(t *testing.T) {
	f := &fakePorts{}
	if err := NewEffects(f).Emit(context.Background(), &EntryAppended{Task: 3, Author: "a", Event: Ev("ev.x"), Touch: true}); err != nil {
		t.Fatal(err)
	}
	wantLog(t, f, "touch 3", "event 3 a ev.x")
}

func TestMentionsParse(t *testing.T) {
	got := Mentions("@claude-a, глянь; и @владелец. Почта a@b.c — нет; `@code` нет;\n```\n@fenced\n```\n@claude-a снова, @owner, @x.")
	want := []string{"claude-a", Owner(), "x"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("упоминания: %q, ждали %q", got, want)
	}
}
