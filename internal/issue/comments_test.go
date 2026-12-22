package issue

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// fakeLog — журнал в памяти: правила комментариев и ленты проверяются без базы.
type fakeLog struct {
	entries map[int64]*Entry
	revs    map[int64][]Revision
	ops     []string
	touched map[int64]bool
	feed    []*Activity
	total   int
	lastQ   FeedQuery
}

func newFakeLog() *fakeLog {
	return &fakeLog{entries: map[int64]*Entry{}, revs: map[int64][]Revision{}, touched: map[int64]bool{1: true}, total: 7}
}

func (l *fakeLog) Entry(_ context.Context, id int64) (*Entry, bool, error) {
	e, ok := l.entries[id]
	if !ok {
		return nil, false, nil
	}
	c := *e
	return &c, true, nil
}
func (l *fakeLog) RevisionCount(_ context.Context, id int64) (int, error) {
	return len(l.revs[id]), nil
}
func (l *fakeLog) Revisions(_ context.Context, id int64) ([]Revision, error) {
	return append([]Revision{}, l.revs[id]...), nil
}
func (l *fakeLog) TaskEntries(context.Context, int64) ([]Entry, error) { return nil, nil }
func (l *fakeLog) Feed(_ context.Context, q FeedQuery) ([]*Activity, int, error) {
	l.lastQ = q
	total := -1
	if q.Total {
		total = l.total
	}
	return l.feed, total, nil
}
func (l *fakeLog) AppendEvent(context.Context, int64, string, i18n.M) (int64, error) { return 0, nil }
func (l *fakeLog) AppendComment(context.Context, int64, string, string) (int64, error) {
	return 0, nil
}
func (l *fakeLog) AddRevision(_ context.Context, id int64, text, author, _, action string) error {
	l.revs[id] = append(l.revs[id], Revision{Text: text, Author: author, Action: action})
	l.ops = append(l.ops, "rev:"+action)
	return nil
}
func (l *fakeLog) SetText(_ context.Context, id int64, text, _ string) error {
	l.entries[id].Text = text
	l.ops = append(l.ops, "text")
	return nil
}
func (l *fakeLog) MarkDeleted(_ context.Context, id int64, by, at string) error {
	l.entries[id].DeletedAt, l.entries[id].DeletedBy, l.entries[id].Text = at, by, ""
	l.ops = append(l.ops, "deleted")
	return nil
}
func (l *fakeLog) PurgeRevisions(_ context.Context, id int64, _ string) (int64, error) {
	l.ops = append(l.ops, "purge")
	return int64(len(l.revs[id])), nil
}

func (l *fakeLog) Write(_ context.Context, fn func(CommentUnit) error) error { return fn(l) }
func (l *fakeLog) EntryTx() EntryTx                                          { return l }
func (l *fakeLog) Stamp() string                                             { return "t" }
func (l *fakeLog) TouchAt(_ context.Context, task int64, _ string) (bool, error) {
	l.ops = append(l.ops, "touch")
	return l.touched[task], nil
}
func (l *fakeLog) DropNotifications(context.Context, int64) error {
	l.ops = append(l.ops, "notif")
	return nil
}
func (l *fakeLog) Emit(_ context.Context, e Event) error {
	switch x := e.(type) {
	case *EntryAppended:
		x.ID = 100
		l.ops = append(l.ops, "emit:"+x.Event.Key+x.Comment)
	case *Mentioned:
		l.ops = append(l.ops, "mention:"+x.Prev+">"+x.Text)
	}
	return nil
}

func TestAddCommentOrder(t *testing.T) {
	ctx, l := context.Background(), newFakeLog()
	if _, err := AddComment(ctx, l, 1, "a", "  "); i18n.ErrKey(err) != "err.comment.empty" || len(l.ops) != 0 {
		t.Fatalf("пустой текст: %v %v", err, l.ops)
	}
	if _, err := AddComment(ctx, l, 2, "a", "x"); i18n.ErrKey(err) != "err.nf.ref" {
		t.Fatalf("нет задачи: %v", err)
	}
	l.ops = nil
	c, err := AddComment(ctx, l, 1, "", " привет ")
	if err != nil || c.ID != 100 || c.Text != "привет" || c.Author == "" {
		t.Fatalf("комментарий: %+v %v", c, err)
	}
	if got := strings.Join(l.ops, ","); got != "touch,emit:привет" {
		t.Fatalf("порядок: %s", got)
	}
	if e := c.Entry(); e.Kind != "comment" || e.ID != 100 {
		t.Fatalf("запись: %+v", e)
	}
}

func TestEditAndDeleteComment(t *testing.T) {
	ctx, l := context.Background(), newFakeLog()
	l.entries[5] = &Entry{ID: 5, Task: 1, Kind: "comment", Author: "claude-a", Text: "старый"}
	l.entries[6] = &Entry{ID: 6, Task: 1, Kind: "event", Author: "claude-a"}

	if _, err := EditComment(ctx, l, 5, "claude-b", "чужое", nil, false); i18n.ErrKey(err) != "err.comment.edit_delete_other" {
		t.Fatalf("чужой: %v", err)
	}
	if _, err := EditComment(ctx, l, 6, "claude-a", "событие", nil, false); i18n.ErrKey(err) != "err.comment.is_event" {
		t.Fatalf("событие: %v", err)
	}
	if _, err := EditComment(ctx, l, 9, "claude-a", "нет", nil, false); i18n.ErrKey(err) != "err.nf.log_entry" {
		t.Fatalf("нет записи: %v", err)
	}
	l.ops = nil
	e, err := EditComment(ctx, l, 5, "claude-a", "новый", nil, false)
	if err != nil || e.Text != "новый" || e.Revisions != 1 {
		t.Fatalf("правка: %+v %v", e, err)
	}
	if got := strings.Join(l.ops, ","); got != "rev:edit,text,touch,mention:старый>новый" {
		t.Fatalf("порядок правки: %s", got)
	}
	l.ops = nil
	if e, err = EditComment(ctx, l, 5, "claude-a", "новый", nil, false); err != nil || len(l.ops) != 0 || e.Revisions != 1 {
		t.Fatalf("тот же текст ничего не пишет: %v %v", err, l.ops)
	}

	if err := DeleteComment(ctx, l, 5, "claude-a", false); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(l.ops, ","); got != "rev:delete,deleted,notif,touch" {
		t.Fatalf("порядок удаления: %s", got)
	}
	if err := DeleteComment(ctx, l, 5, "claude-a", false); i18n.ErrKey(err) != "err.comment.already_deleted" {
		t.Fatalf("повторное удаление: %v", err)
	}
}

func TestPurgeCommentHistory(t *testing.T) {
	ctx, l := context.Background(), newFakeLog()
	l.entries[5] = &Entry{ID: 5, Task: 1, Kind: "comment"}
	l.entries[6] = &Entry{ID: 6, Task: 1, Kind: "event"}
	if _, err := PurgeCommentHistory(ctx, l, 6); i18n.ErrKey(err) != "err.comment.event_no_history" {
		t.Fatalf("событие: %v", err)
	}
	l.ops = nil
	if _, err := PurgeCommentHistory(ctx, l, 5); i18n.ErrKey(err) != "err.comment.no_history" {
		t.Fatalf("без истории: %v", err)
	}
	l.revs[5] = []Revision{{Text: "x"}, {Text: "y"}}
	l.ops = nil
	if n, err := PurgeCommentHistory(ctx, l, 5); err != nil || n != 2 || l.ops[len(l.ops)-1] != "emit:ev.history_erased" {
		t.Fatalf("стирание: %d %v %v", n, err, l.ops)
	}
}

func TestEntryRightsFollowTaskProject(t *testing.T) {
	ctx, l := context.Background(), newFakeLog()
	l.entries[5] = &Entry{ID: 5, Task: 1, Kind: "comment"}
	l.entries[6] = &Entry{ID: 6, Task: 2, Kind: "comment"}
	l.entries[7] = &Entry{ID: 7, Task: 3, Kind: "comment"}
	tasks := fakeTaskProjects{1: "a", 2: "b", 3: "c"}
	rights := fakeRights{scoped: true, see: map[string]bool{"a": true, "b": true}, write: map[string]bool{"a": true}}
	free := fakeRights{}

	for name, c := range map[string]struct {
		got  error
		want string
	}{
		"запись в свою":  {second(CheckEntryWrite(ctx, l, tasks, rights, 5, "", false, false)), ""},
		"читатель":       {second(CheckEntryWrite(ctx, l, tasks, rights, 6, "", false, false)), "err.forbidden.task_perm"},
		"невидимая":      {second(CheckEntryWrite(ctx, l, tasks, rights, 7, "", false, false)), "err.nf.ref"},
		"нет записи":     {second(CheckEntryWrite(ctx, l, tasks, rights, 99, "", false, false)), "err.nf.ref"},
		"без принципала": {second(CheckEntryWrite(ctx, l, tasks, free, 99, "", false, false)), ""},
	} {
		if c.want == "" && c.got != nil || c.want != "" && i18n.ErrKey(c.got) != c.want {
			t.Errorf("%s: %v, ждали %q", name, c.got, c.want)
		}
	}

	if _, _, err := CommentHistory(ctx, l, tasks, rights, nil, 7); i18n.ErrKey(err) != "err.nf.ref" {
		t.Errorf("история невидимой: %v", err)
	}
	if _, _, err := CommentHistory(ctx, l, tasks, free, nil, 99); i18n.ErrKey(err) != "err.nf.log_entry" {
		t.Errorf("история без принципала: %v", err)
	}
	l.revs[5] = []Revision{{Text: "x"}}
	e, revs, err := CommentHistory(ctx, l, tasks, rights, nil, 5)
	if err != nil || e.Revisions != 1 || len(revs) != 1 {
		t.Errorf("история: %+v %v %v", e, revs, err)
	}
}

type feedRightsFake struct {
	fakeRights
	admin bool
}

func (r feedRightsFake) SeesAll(context.Context) bool { return r.admin || !r.scoped }

type fakeProjExists struct {
	ProjectRepo
	exists bool
}

func (p fakeProjExists) ProjectExists(context.Context, string) (bool, error) { return p.exists, nil }

// redactFail — чтение видимости не прошло.
type redactFail struct{}

var errRedact = errors.New("read failed")

func (redactFail) RedactLog(context.Context, []Entry) ([]Entry, error) { return nil, errRedact }

type redactOdd struct{}

// RedactLog прячет записи с нечётным номером.
func (redactOdd) RedactLog(_ context.Context, es []Entry) ([]Entry, error) {
	var out []Entry
	for _, e := range es {
		if e.ID%2 == 0 {
			out = append(out, e)
		}
	}
	return out, nil
}

func TestReadActivity(t *testing.T) {
	ctx, l := context.Background(), newFakeLog()
	for i := int64(1); i <= 5; i++ {
		l.feed = append(l.feed, &Activity{Entry: Entry{ID: i}})
	}
	free := feedRightsFake{}
	proj := fakeProjExists{exists: true}

	if _, err := ReadActivity(ctx, l, proj, free, redactOdd{}, ActivityFilter{Kind: "x"}); i18n.ErrKey(err) != "err.comment.kind" {
		t.Fatalf("вид: %v", err)
	}
	if _, err := ReadActivity(ctx, l, fakeProjExists{}, free, redactOdd{}, ActivityFilter{Project: "p", Kind: "x"}); i18n.ErrKey(err) != "err.nf.project" {
		t.Fatalf("проект раньше вида: %v", err)
	}

	p, err := ReadActivity(ctx, l, proj, free, redactOdd{}, ActivityFilter{Limit: 3, Author: "  claude-a "})
	if err != nil || len(p.Items) != 3 || !p.More || p.LastID != 3 || p.Total != -1 {
		t.Fatalf("страница: %+v %v", p, err)
	}
	if l.lastQ.Limit != 4 || l.lastQ.Author != "claude-a" || l.lastQ.Total {
		t.Fatalf("запрос: %+v", l.lastQ)
	}
	if p, _ = ReadActivity(ctx, l, proj, free, redactOdd{}, ActivityFilter{Limit: 999}); l.lastQ.Limit != 51 {
		t.Fatalf("вне постраничного режима лимит сводится к 50: %+v", l.lastQ)
	}
	if _, _ = ReadActivity(ctx, l, proj, free, redactOdd{}, ActivityFilter{Limit: 999, Page: true, WithTotal: true}); l.lastQ.Limit != 1000 || !l.lastQ.Total {
		t.Fatalf("постраничный режим: %+v", l.lastQ)
	}

	// Читающий под принципалом: итог не считается, скрытые события не отдаются, LastID — до скрытия.
	reader := feedRightsFake{fakeRights: fakeRights{scoped: true, see: map[string]bool{}}}
	p, err = ReadActivity(ctx, l, proj, reader, redactOdd{}, ActivityFilter{Limit: 5, Page: true, WithTotal: true})
	if err != nil || len(p.Items) != 2 || p.LastID != 5 || p.Total != -1 || p.Items[0].ID != 2 {
		t.Fatalf("читающий: %+v %v", p, err)
	}
	reader.admin = true
	if p, err = ReadActivity(ctx, l, proj, reader, redactOdd{}, ActivityFilter{Limit: 5, Page: true, WithTotal: true}); err != nil || len(p.Items) != 5 || p.Total != 7 {
		t.Fatalf("администратор: %+v %v", p, err)
	}
}
