package issue

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Пользователи, уведомления и разбор ссылок: решения на фейках, без базы. Пароли выдуманные.

func wantErr(t *testing.T, err error, kind error, what string) {
	t.Helper()
	if !errors.Is(err, kind) {
		t.Fatalf("%s: ждали %v, получили %v", what, kind, err)
	}
}

func TestCheckPassword(t *testing.T) {
	for pw, ok := range map[string]bool{"": false, "1234567": false, "12345678": true, strings.Repeat("p", 72): true, strings.Repeat("p", 73): false} {
		if err := CheckPassword(pw, false); (err == nil) != ok {
			t.Errorf("пароль длины %d: %v", len(pw), err)
		}
	}
	for pw, ok := range map[string]bool{strings.Repeat("p", 11): false, strings.Repeat("p", 12): true} {
		if err := CheckPassword(pw, true); (err == nil) != ok {
			t.Errorf("администратору, длина %d: %v", len(pw), err)
		}
	}
}

type fakeNotify struct {
	checked string
	marked  int
	items   []*Notification
	lastQ   NotifyQuery
}

func (f *fakeNotify) Addressee(_ context.Context, who string) string { return who }
func (f *fakeNotify) Unread(context.Context, string) (int, error)    { return 7, nil }
func (f *fakeNotify) Notifications(_ context.Context, q NotifyQuery) ([]*Notification, int, error) {
	f.lastQ = q
	n := min(len(f.items), q.Limit)
	return f.items[:n], -1, nil
}
func (f *fakeNotify) Watchers(_ context.Context, _ int64, _ string) ([]Watcher, error) {
	return []Watcher{{Who: f.checked}}, nil
}
func (f *fakeNotify) Write(_ context.Context, fn func(NotificationTx) error) error { return fn(f) }
func (f *fakeNotify) TaskExists(context.Context, int64) (bool, error)              { return true, nil }
func (f *fakeNotify) MarkRead(_ context.Context, who string, ids []int64, all bool) (int, error) {
	f.checked = who
	f.marked = len(ids)
	return f.marked, nil
}
func (f *fakeNotify) AddWatcher(_ context.Context, _ int64, who string) error {
	f.checked = who
	return nil
}
func (f *fakeNotify) RemoveWatcher(context.Context, int64, string) error   { return nil }
func (f *fakeNotify) Prune(context.Context, int, int, string) (int, error) { return 0, nil }

func TestMarkReadRules(t *testing.T) {
	ctx := context.Background()
	f := &fakeNotify{}
	_, err := MarkRead(ctx, f, f, " ", []int64{1}, false)
	wantErr(t, err, i18n.ErrInvalid, "нет адресата")
	_, err = MarkRead(ctx, f, f, "claude-ba", nil, false)
	wantErr(t, err, i18n.ErrInvalid, "ни номеров, ни all")
	_, err = MarkRead(ctx, f, f, "claude-ba", make([]int64, NotifyMax*5+1), false)
	wantErr(t, err, i18n.ErrInvalid, "слишком много")
	if n, err := MarkRead(ctx, f, f, "me", []int64{1, 2}, false); err != nil || n != 2 || f.checked != Owner() {
		t.Fatalf("me — владелец: %d %v %q", n, err, f.checked)
	}
	if _, err := MarkRead(ctx, f, f, "claude-ba", nil, true); err != nil {
		t.Fatalf("all без номеров: %v", err)
	}
}

func TestWatchRules(t *testing.T) {
	ctx := context.Background()
	f := &fakeNotify{}
	for _, who := range []string{"", "  ", "api", "неизвестно", strings.Repeat("я", 65)} {
		_, err := Watch(ctx, f, 1, who, true)
		wantErr(t, err, i18n.ErrInvalid, who)
	}
	ws, err := Watch(ctx, f, 1, "owner", true)
	if err != nil || len(ws) != 1 || f.checked != Owner() {
		t.Fatalf("owner — владелец: %v %v %q", ws, err, f.checked)
	}
	if _, err := Watch(ctx, f, 1, strings.Repeat("я", 64), true); err != nil {
		t.Fatalf("64 символа допустимы: %v", err)
	}
}

func TestReadNotificationsRules(t *testing.T) {
	ctx := context.Background()
	long := strings.Repeat("я", 300)
	f := &fakeNotify{items: []*Notification{
		{ID: 4, EntryKind: "event", Text: "a"}, {ID: 3, EntryKind: "comment", Text: " b   " + long}, {ID: 2, EntryKind: "event", Text: "c"},
	}}
	free := feedRightsFake{}

	p, err := ReadNotifications(ctx, f, free, redactOdd{}, NotifyFilter{Who: "  ", Limit: 999})
	if err != nil || f.lastQ.Who != Owner() || f.lastQ.Limit != 50 || len(p.Items) != 3 || p.Unread != 7 || p.Total != -1 || p.More {
		t.Fatalf("умолчания: %+v %+v %v", p, f.lastQ, err)
	}
	if got := p.Items[1].Text; len([]rune(got)) != 241 || !strings.HasPrefix(got, "b я") {
		t.Fatalf("начало записи: %q", got)
	}

	p, err = ReadNotifications(ctx, f, free, redactOdd{}, NotifyFilter{Limit: 2, Page: true, WithTotal: true})
	if err != nil || f.lastQ.Limit != 3 || !f.lastQ.Total || len(p.Items) != 2 || !p.More || p.LastID != 3 {
		t.Fatalf("страница: %+v %+v %v", p, f.lastQ, err)
	}

	scoped := feedRightsFake{fakeRights: fakeRights{scoped: true}}
	p, _ = ReadNotifications(ctx, f, scoped, redactOdd{}, NotifyFilter{Limit: 5, Page: true, WithTotal: true})
	if f.lastQ.Total || len(p.Items) != 2 || p.Items[0].ID != 4 {
		t.Fatalf("у не-админа без числа, скрытые события убраны: %+v %+v", p, f.lastQ)
	}
}

// Сбой чтения видимости — отказ, а не пустой список; у видящего всё скрывать нечего, и сбой его не касается.
func TestRedactFailureIsAnError(t *testing.T) {
	ctx := context.Background()
	n := &fakeNotify{items: []*Notification{{ID: 4, EntryKind: "event", Text: "a"}}}
	l := newFakeLog()
	l.feed = []*Activity{{Entry: Entry{ID: 2, Kind: "event"}}}
	scoped, free := feedRightsFake{fakeRights: fakeRights{scoped: true}}, feedRightsFake{}

	if p, err := ReadNotifications(ctx, n, scoped, redactFail{}, NotifyFilter{}); p != nil || !errors.Is(err, errRedact) {
		t.Errorf("уведомления: %+v %v", p, err)
	}
	if p, err := ReadActivity(ctx, l, fakeProjExists{exists: true}, scoped, redactFail{}, ActivityFilter{}); p != nil || !errors.Is(err, errRedact) {
		t.Errorf("лента: %+v %v", p, err)
	}
	if p, err := ReadNotifications(ctx, n, free, redactFail{}, NotifyFilter{}); err != nil || len(p.Items) != 1 {
		t.Errorf("уведомления без ограничений: %+v %v", p, err)
	}
	if p, err := ReadActivity(ctx, l, fakeProjExists{exists: true}, free, redactFail{}, ActivityFilter{}); err != nil || len(p.Items) != 1 {
		t.Errorf("лента без ограничений: %+v %v", p, err)
	}
}

type fakeRefs struct {
	bySeq   map[string]int64
	old     map[string]int64
	sprints map[string]string // имя → состояние; ключ «#n» — по номеру
	active  int64
	next    int64
}

func (f *fakeRefs) TaskBySeq(ctx context.Context, prefix string, seq int64) (int64, bool, error) {
	id, ok := f.bySeq[prefix+"-"+itoa(seq)]
	return id, ok, nil
}
func (f *fakeRefs) TaskByOldKey(ctx context.Context, key string) (int64, bool, error) {
	id, ok := f.old[key]
	return id, ok, nil
}
func (f *fakeRefs) ActiveSprint(ctx context.Context) (int64, string, bool, error) {
	return f.active, "active", f.active != 0, nil
}
func (f *fakeRefs) NextSprint(ctx context.Context) (int64, string, bool, error) {
	return f.next, "planned", f.next != 0, nil
}
func (f *fakeRefs) SprintByID(ctx context.Context, id int64) (string, bool, error) {
	s, ok := f.sprints["#"+itoa(id)]
	return s, ok, nil
}
func (f *fakeRefs) SprintByName(ctx context.Context, name string) (int64, string, bool, error) {
	s, ok := f.sprints[name]
	return 7, s, ok, nil
}
func (f *fakeRefs) OpenSprintNames(ctx context.Context) []string { return []string{"S1", "S2"} }

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

func TestResolveRef(t *testing.T) {
	f := &fakeRefs{bySeq: map[string]int64{"DX-1": 11}, old: map[string]int64{"DV-2": 22}}
	for ref, want := range map[string]int64{"5": 5, "#5": 5, " #5 ": 5, "DX-1": 11, "dx-1": 11, "DX-001": 11, "DV-2": 22} {
		if got, err := ResolveRef(context.Background(), f, ref); err != nil || got != want {
			t.Errorf("%q → %d %v, ждали %d", ref, got, err, want)
		}
	}
	for ref, kind := range map[string]error{"": i18n.ErrInvalid, "0": i18n.ErrInvalid, "-5": i18n.ErrInvalid, "abc": i18n.ErrInvalid,
		"DX-0": i18n.ErrInvalid, "DX1": i18n.ErrInvalid, "ZZ-9": i18n.ErrNotFound, "99999999999999999999": i18n.ErrInvalid} {
		if _, err := ResolveRef(context.Background(), f, ref); !errors.Is(err, kind) {
			t.Errorf("%q: %v, ждали %v", ref, err, kind)
		}
	}
	if NormKeyRef(" #tsk-012 ") != "TSK-12" || NormKeyRef("abc") != "ABC" {
		t.Errorf("NormKeyRef: %q %q", NormKeyRef(" #tsk-012 "), NormKeyRef("abc"))
	}
}

func TestResolveAny(t *testing.T) {
	r := func(ref string) (int64, error) { return int64(len(ref)), nil }
	for v, want := range map[any]int64{nil: 0, 5.0: 5, int64(6): 6, 7: 7, "": 0, "  ": 0, "DX-1": 4} {
		if got, err := ResolveAny(v, r); err != nil || got != want {
			t.Errorf("%v → %d %v, ждали %d", v, got, err, want)
		}
	}
	for _, v := range []any{1.5, -1.0, true, []int{1}, map[string]any{}} {
		if _, err := ResolveAny(v, r); !errors.Is(err, i18n.ErrInvalid) {
			t.Errorf("%v: %v", v, err)
		}
	}
}

func TestResolveSprint(t *testing.T) {
	f := &fakeRefs{sprints: map[string]string{"S1": "planned", "Old": "closed", "#3": "planned", "#4": "closed"}}
	for _, none := range []string{"", " 0 ", "NONE", "-", "Backlog"} {
		if got, _, err := ResolveSprint(context.Background(), f, none); err != nil || got != nil {
			t.Errorf("%q: %v %v", none, got, err)
		}
	}
	for _, bad := range []string{"active", "current", "ghost", "#9", "9", "Old", "#4"} {
		if _, _, err := ResolveSprint(context.Background(), f, bad); !errors.Is(err, i18n.ErrInvalid) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if got, marked, err := ResolveSprint(context.Background(), f, "next"); err != nil || got != nil || !marked {
		t.Errorf("next без запланированного: %v %v %v", got, marked, err)
	}
	f.active, f.next = 5, 6
	for ref, want := range map[string]int64{"Active": 5, "current": 5, "NEXT": 6, "S1": 7, "#3": 3, "3": 3} {
		if got, _, err := ResolveSprint(context.Background(), f, ref); err != nil || got == nil || *got != want {
			t.Errorf("%q: %v %v, ждали %d", ref, got, err, want)
		}
	}
}
