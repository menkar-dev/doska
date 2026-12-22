package issue

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/menkar-dev/doska/internal/i18n"
)

// memLinks — граф связей в памяти: правила связей проверяются без базы.
type memLinks struct {
	LinkScope
	tasks   map[int64]memTask
	links   map[[3]any]bool // {kind, src, dst}
	events  []string
	removed int
}

type memTask struct {
	project  string
	typ      string
	archived bool
}

func newMemLinks() *memLinks {
	return &memLinks{tasks: map[int64]memTask{}, links: map[[3]any]bool{}}
}

func (m *memLinks) add(id int64, typ string) { m.tasks[id] = memTask{project: "p", typ: typ} }

func (m *memLinks) Emit(ctx context.Context, e Event) error {
	if a, ok := e.(*EntryAppended); ok {
		m.events = append(m.events, a.Event.Key)
	}
	return nil
}
func (m *memLinks) TaskLabel(ctx context.Context, id int64) string { return "T" + string(rune('0'+id)) }
func (m *memLinks) ParentOf(ctx context.Context, id int64) (int64, error) {
	for k := range m.links {
		if k[0] == "parent" && k[2].(int64) == id {
			return k[1].(int64), nil
		}
	}
	return 0, nil
}
func (m *memLinks) LinkTarget(ctx context.Context, id int64) (LinkTarget, error) {
	t, ok := m.tasks[id]
	if !ok {
		return LinkTarget{}, i18n.NotFound("err.nf.issue_id", id)
	}
	return LinkTarget{Project: t.project, Archived: t.archived}, nil
}
func (m *memLinks) LinkExists(ctx context.Context, kind string, src, dst int64) (bool, error) {
	return m.links[[3]any{kind, src, dst}], nil
}
func (m *memLinks) LinkedFrom(ctx context.Context, kind string, src int64) ([]int64, error) {
	var out []int64
	for k := range m.links {
		if k[0] == kind && k[1].(int64) == src {
			out = append(out, k[2].(int64))
		}
	}
	return out, nil
}
func (m *memLinks) InsertLink(ctx context.Context, kind string, src, dst int64) error {
	m.links[[3]any{kind, src, dst}] = true
	return nil
}
func (m *memLinks) DeleteLink(ctx context.Context, kind string, src, dst int64) (bool, error) {
	k := [3]any{kind, src, dst}
	ok := m.links[k]
	delete(m.links, k)
	return ok, nil
}
func (m *memLinks) TypeFacts(ctx context.Context, id int64) (TypeFacts, error) {
	f := TypeFacts{Type: m.tasks[id].typ, Kids: map[string][]int64{}}
	for k := range m.links {
		if k[0] != "parent" {
			continue
		}
		if k[2].(int64) == id {
			f.Parent = k[1].(int64)
			f.ParentType = m.tasks[f.Parent].typ
		}
		if k[1].(int64) == id {
			kid := k[2].(int64)
			f.Kids[m.tasks[kid].typ] = append(f.Kids[m.tasks[kid].typ], kid)
		}
	}
	return f, nil
}

func TestCanonLink(t *testing.T) {
	cases := []struct {
		typ            string
		from, to       int64
		kind           string
		wantSrc, wantD int64
	}{
		{"blocks", 1, 2, "blocks", 1, 2},
		{"blocked_by", 1, 2, "blocks", 2, 1},
		{" Relates ", 5, 2, "relates_to", 2, 5},
		{"parent_of", 1, 2, "parent", 1, 2},
		{"child_of", 1, 2, "parent", 2, 1},
		{"duplicated_by", 1, 2, "duplicates", 2, 1},
	}
	for _, c := range cases {
		kind, src, dst, err := CanonLink(c.from, c.typ, c.to)
		if err != nil || kind != c.kind || src != c.wantSrc || dst != c.wantD {
			t.Errorf("%q: %s %d→%d %v", c.typ, kind, src, dst, err)
		}
	}
	if _, _, _, err := CanonLink(1, "friends", 2); !errors.Is(err, i18n.ErrInvalid) {
		t.Errorf("неизвестный вид: %v", err)
	}
}

func TestAddLinkRules(t *testing.T) {
	type step struct {
		from  int64
		typ   string
		to    int64
		key   string // ключ отказа; пусто — удача
		added bool
	}
	cases := []struct {
		name  string
		tasks map[int64]string
		steps []step
	}{
		{"blocks and duplicate", map[int64]string{1: "task", 2: "task"}, []step{
			{1, "blocks", 2, "", true},
			{1, "blocked_by", 2, "err.link.cycle_block", false},
			{1, "blocks", 2, "", false},
			{2, "blocks", 1, "err.link.cycle_block", false},
		}},
		{"long cycle", map[int64]string{1: "task", 2: "task", 3: "task"}, []step{
			{1, "blocks", 2, "", true}, {2, "blocks", 3, "", true}, {3, "blocks", 1, "err.link.cycle_block", false},
		}},
		{"self", map[int64]string{1: "task"}, []step{{1, "relates_to", 1, "err.link.self", false}}},
		{"unknown type", map[int64]string{1: "task", 2: "task"}, []step{{1, "friends", 2, "err.link.type", false}}},
		{"unknown task", map[int64]string{1: "task"}, []step{{1, "blocks", 9, "err.nf.issue_id", false}}},
		{"mutual duplicates", map[int64]string{1: "task", 2: "task"}, []step{
			{1, "duplicates", 2, "", true}, {1, "duplicated_by", 2, "err.link.mutual_dup", false},
		}},
		{"one parent", map[int64]string{1: "epic", 2: "epic", 3: "task"}, []step{
			{1, "parent_of", 3, "", true}, {2, "parent_of", 3, "err.link.has_parent", false}, {3, "subtask_of", 2, "err.link.has_parent", false},
		}},
		{"hierarchy cycle", map[int64]string{1: "task", 2: "task"}, []step{
			{1, "parent_of", 2, "", true}, {2, "parent_of", 1, "err.link.cycle_hierarchy", false},
		}},
		{"subtask under epic", map[int64]string{1: "epic", 2: "subtask"}, []step{{1, "parent_of", 2, "err.type.subtask_epic_parent", false}}},
		{"subtask with children", map[int64]string{1: "subtask", 2: "task"}, []step{{1, "parent_of", 2, "err.type.subtask_children", false}}},
		{"epic under task", map[int64]string{1: "task", 2: "epic"}, []step{{1, "parent_of", 2, "err.type.epic_parent", false}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := newMemLinks()
			for id, typ := range c.tasks {
				m.add(id, typ)
			}
			for i, s := range c.steps {
				added, err := AddLink(context.Background(), m, s.from, s.typ, s.to, "a")
				if s.key == "" {
					if err != nil || added != s.added {
						t.Fatalf("шаг %d: added=%v err=%v", i, added, err)
					}
					continue
				}
				if err == nil || i18n.ErrKey(err) != s.key {
					t.Fatalf("шаг %d: ждали %s, получили %v", i, s.key, err)
				}
				if added {
					t.Fatalf("шаг %d: отказ с added", i)
				}
			}
		})
	}
}

func TestAddLinkRejectsArchivedAndWritesBothSides(t *testing.T) {
	m := newMemLinks()
	m.add(1, "task")
	m.add(2, "task")
	if _, err := AddLink(context.Background(), m, 1, "blocks", 2, "a"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(m.events, ","); got != "ev.link_added,ev.link_added" {
		t.Fatalf("события: %s", got)
	}
	m.tasks[2] = memTask{project: "old", typ: "task", archived: true}
	m.events = nil
	if _, err := AddLink(context.Background(), m, 1, "relates_to", 2, "a"); i18n.ErrKey(err) != "err.link.archived" || len(m.events) != 0 {
		t.Fatalf("архив: %v %v", err, m.events)
	}
}

func TestCommentRights(t *testing.T) {
	own := &Entry{ID: 1, Kind: "comment", Author: "claude-a"}
	cases := []struct {
		name      string
		c         *Entry
		author    string
		anyAuthor bool
		del       bool
		key       string
	}{
		{"own edit", own, "claude-a", false, false, ""},
		{"own delete", own, "claude-a", false, true, ""},
		{"other edit", own, "claude-b", false, false, "err.comment.edit_delete_other"},
		{"other delete", own, "claude-b", false, true, "err.comment.edit_delete_other"},
		{"owners by token", &Entry{ID: 2, Kind: "comment", Author: Owner()}, Owner(), false, false, "err.comment.owner_token"},
		{"event", &Entry{ID: 3, Kind: "event"}, "claude-a", true, false, "err.comment.is_event"},
		{"deleted", &Entry{ID: 4, Kind: "comment", Author: "claude-a", DeletedAt: "x"}, "claude-a", false, false, "err.comment.already_deleted"},
		{"admin edits own", own, "claude-a", true, false, ""},
		{"admin edits other", own, "owner", true, false, "err.comment.edit_other"},
		{"admin deletes other", own, "owner", true, true, ""},
	}
	for _, c := range cases {
		err := CommentRights(c.c, c.author, c.anyAuthor, c.del)
		if (err == nil) != (c.key == "") || (err != nil && i18n.ErrKey(err) != c.key) {
			t.Errorf("%s: %v, ждали %q", c.name, err, c.key)
		}
	}
}

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]int{
		"1h 30m": 90, "1h30m": 90, "90m": 90, "1.5h": 90, "1,5": 90, "2": 120, "45 мин": 45,
		"2ч": 120, "1 час": 60, "3 часа": 180, "1d": 480, "1дн": 480, "1д 1ч": 540, "15min": 15, "24h": 1440,
	} {
		got, err := ParseDuration(in)
		if err != nil || got != want {
			t.Errorf("%q → %d %v, ждали %d", in, got, err, want)
		}
	}
	for bad, key := range map[string]string{
		"": "err.worklog.empty_time", "abc": "err.worklog.time_format", "1x": "err.worklog.time_format", "0": "err.worklog.time_min",
		"25h": "err.worklog.time_max", "1h abc": "err.worklog.time_format", "-1h": "err.worklog.time_format",
	} {
		if _, err := ParseDuration(bad); err == nil || i18n.ErrKey(err) != key {
			t.Errorf("%q: %v, ждали %s", bad, err, key)
		}
	}
}

func TestWorklogRights(t *testing.T) {
	own := &Worklog{ID: 1, Author: "claude-a"}
	if err := CanDeleteWorklog(own, "claude-a", false); err != nil {
		t.Errorf("своя: %v", err)
	}
	if err := CanDeleteWorklog(own, "claude-b", false); i18n.ErrKey(err) != "err.forbidden.worklog_other" {
		t.Errorf("чужая: %v", err)
	}
	if err := CanDeleteWorklog(&Worklog{ID: 2, Author: "owner"}, "owner", false); i18n.ErrKey(err) != "err.forbidden.worklog_owner" {
		t.Errorf("владельца по токену: %v", err)
	}
	if err := CanDeleteWorklog(&Worklog{ID: 2, Author: Owner()}, "claude-b", true); err != nil {
		t.Errorf("администратор: %v", err)
	}
}

func TestRemainingMin(t *testing.T) {
	h, e := 2.0, 30
	if got := RemainingMin(&e, &h, 10); *got != 30 {
		t.Errorf("явный: %d", *got)
	}
	if got := RemainingMin(nil, &h, 100); *got != 20 {
		t.Errorf("от оценки: %d", *got)
	}
	if got := RemainingMin(nil, &h, 500); *got != 0 {
		t.Errorf("не ниже нуля: %d", *got)
	}
	if RemainingMin(nil, nil, 5) != nil {
		t.Error("без оценки остатка нет")
	}
}

func TestCheckFileName(t *testing.T) {
	for in, want := range map[string]string{"a.txt": "a.txt", `..\..\etc/x.html`: "x.html", "  п.txt ": "п.txt"} {
		if got, err := CheckFileName(in); err != nil || got != want {
			t.Errorf("%q → %q %v", in, got, err)
		}
	}
	for in, key := range map[string]string{
		"": "err.attach.no_name", ".": "err.attach.no_name", `a"b`: "err.attach.name_chars", "a\x01": "err.attach.name_chars",
		strings.Repeat("я", 201): "err.attach.name_format", "\xff.txt": "err.attach.name_format",
	} {
		if _, err := CheckFileName(in); err == nil || i18n.ErrKey(err) != key {
			t.Errorf("%q: %v, ждали %s", in, err, key)
		}
	}
	if got := DetectMime([]byte("\x89PNG\r\n\x1a\n\x00")); got != "image/png" {
		t.Errorf("png: %s", got)
	}
	if got := DetectMime([]byte("<html><body>")); !strings.HasPrefix(got, "text/html") {
		t.Errorf("html: %s", got)
	}
}

func TestAttachDeleteRights(t *testing.T) {
	a := &Attachment{Name: "a.txt", Author: "claude-a"}
	if err := CanDeleteAttachment(a, "claude-a", false); err != nil {
		t.Errorf("своё: %v", err)
	}
	if err := CanDeleteAttachment(a, "claude-b", false); i18n.ErrKey(err) != "err.attach.delete_other" {
		t.Errorf("чужое: %v", err)
	}
	if err := CanDeleteAttachment(&Attachment{Author: Owner()}, "claude-a", false); i18n.ErrKey(err) != "err.attach.delete_owner" {
		t.Errorf("владельца: %v", err)
	}
	if err := CanDeleteAttachment(&Attachment{Author: Owner()}, "claude-a", true); err != nil {
		t.Errorf("администратор: %v", err)
	}
}

// memAttach — хранилище вложений в памяти: лимиты и отказы проверяются без базы и файлов.
type memAttach struct {
	AttachTx
	lim       AttachLimits
	noFiles   bool
	archived  bool
	known     bool
	used      int64
	count     int
	discarded bool
	dropped   bool
	released  bool
	inserted  bool
	failWrite error
}

func (m *memAttach) Limits() (AttachLimits, bool) { return m.lim, !m.noFiles }
func (m *memAttach) CheckProjectWritable(context.Context, int64) error {
	return nil
}
func (m *memAttach) Stage(r io.Reader) (*Upload, error) {
	b, _ := io.ReadAll(io.LimitReader(r, m.lim.Max+1))
	return &Upload{Sum: "s", Size: int64(len(b)), Head: b}, nil
}
func (m *memAttach) Discard(*Upload) { m.discarded = true }
func (m *memAttach) Publish(*Upload) (bool, func(), error) {
	return true, func() { m.released = true }, nil
}
func (m *memAttach) DropUnused(context.Context, string) { m.dropped = true }
func (m *memAttach) Reclaim(context.Context)            {}
func (m *memAttach) Open(*Attachment) (io.ReadCloser, error) {
	return nil, nil
}
func (m *memAttach) Write(_ context.Context, fn func(AttachScope) error) error {
	if m.failWrite != nil {
		return m.failWrite
	}
	return fn(m)
}
func (m *memAttach) Emit(context.Context, Event) error { return nil }
func (m *memAttach) ProjectOfTask(context.Context, int64) (string, bool, error) {
	return "p", true, nil
}
func (m *memAttach) ProjectWritable(context.Context, string) error {
	if m.archived {
		return i18n.Invalid("err.project.archived")
	}
	return nil
}
func (m *memAttach) HasContent(context.Context, string) (bool, error)     { return m.known, nil }
func (m *memAttach) UsedBytes(ctx context.Context) (int64, error)         { return m.used, nil }
func (m *memAttach) KeptNote(ctx context.Context) string                  { return "" }
func (m *memAttach) CountAttachments(context.Context, int64) (int, error) { return m.count, nil }
func (m *memAttach) Touch(context.Context, int64) error                   { return nil }
func (m *memAttach) InsertAttachment(context.Context, int64, string, string, int64, string, string) (int64, error) {
	m.inserted = true
	return 7, nil
}

func TestAttachRules(t *testing.T) {
	cases := []struct {
		name  string
		m     memAttach
		body  string
		key   string
		check func(*testing.T, *memAttach)
	}{
		{"ok", memAttach{lim: AttachLimits{Max: 10, Total: 100}}, "abc", "", func(t *testing.T, m *memAttach) {
			if !m.inserted || !m.released {
				t.Error("строка не вставлена или блокировка не снята")
			}
		}},
		{"no directory", memAttach{noFiles: true}, "abc", "err.attach.disabled", nil},
		{"too large", memAttach{lim: AttachLimits{Max: 3}}, "abcd", "err.attach.too_large", func(t *testing.T, m *memAttach) {
			if !m.discarded {
				t.Error("временный файл не убран")
			}
		}},
		{"empty", memAttach{lim: AttachLimits{Max: 3}}, "", "err.attach.empty", func(t *testing.T, m *memAttach) {
			if !m.discarded {
				t.Error("временный файл не убран")
			}
		}},
		{"quota full", memAttach{lim: AttachLimits{Max: 10, Total: 10}, used: 8}, "abc", "err.attach.storage_full", func(t *testing.T, m *memAttach) {
			if !m.dropped || m.inserted {
				t.Error("новый файл без строки должен уйти")
			}
		}},
		{"quota skipped for known content", memAttach{lim: AttachLimits{Max: 10, Total: 10}, used: 10, known: true}, "abc", "", nil},
		{"per task limit", memAttach{lim: AttachLimits{Max: 10}, count: AttachPerTask}, "abc", "err.attach.limit", nil},
		{"archived", memAttach{lim: AttachLimits{Max: 10}, archived: true}, "abc", "err.project.archived", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := c.m
			id, err := Attach(context.Background(), &m, &m, 1, "a.txt", "claude-a", strings.NewReader(c.body))
			if c.key == "" {
				if err != nil || id != 7 {
					t.Fatalf("id=%d err=%v", id, err)
				}
			} else if err == nil || i18n.ErrKey(err) != c.key {
				t.Fatalf("ждали %s, получили %v", c.key, err)
			}
			if c.check != nil {
				c.check(t, &m)
			}
		})
	}
}

type attachReads map[int64]*Attachment

func (m attachReads) Attachment(_ context.Context, id int64) (*Attachment, bool, error) {
	a, ok := m[id]
	return a, ok, nil
}

func (m attachReads) TaskAttachments(context.Context, int64) ([]*Attachment, error) { return nil, nil }

func TestAttachmentRightsFollowTaskProject(t *testing.T) {
	ctx := context.Background()
	r := attachReads{5: {ID: 5, Task: 1}, 6: {ID: 6, Task: 2}, 7: {ID: 7, Task: 3}}
	tasks := fakeTaskProjects{1: "a", 2: "b", 3: "c"}
	rights := fakeRights{scoped: true, see: map[string]bool{"a": true, "b": true}, write: map[string]bool{"a": true}}
	free := fakeRights{}
	for name, c := range map[string]struct {
		got  error
		want string
	}{
		"запись в свою":  {second(CheckAttachmentDelete(ctx, r, tasks, rights, 5, "", false)), ""},
		"читатель":       {second(CheckAttachmentDelete(ctx, r, tasks, rights, 6, "", false)), "err.forbidden.task_perm"},
		"невидимая":      {second(CheckAttachmentDelete(ctx, r, tasks, rights, 7, "", false)), "err.nf.ref"},
		"нет вложения":   {second(CheckAttachmentDelete(ctx, r, tasks, rights, 99, "", false)), "err.nf.ref"},
		"без принципала": {second(CheckAttachmentDelete(ctx, r, tasks, free, 99, "", false)), ""},
	} {
		if c.want == "" && c.got != nil || c.want != "" && i18n.ErrKey(c.got) != c.want {
			t.Errorf("%s: %v, ждали %q", name, c.got, c.want)
		}
	}
	if _, err := LoadAttachment(ctx, r, tasks, rights, 7); i18n.ErrKey(err) != "err.nf.ref" {
		t.Errorf("чтение невидимой: %v", err)
	}
	if _, err := LoadAttachment(ctx, r, tasks, rights, 99); i18n.ErrKey(err) != "err.nf.ref" {
		t.Errorf("нет вложения под принципалом: %v", err)
	}
	if _, err := LoadAttachment(ctx, r, tasks, free, 99); i18n.ErrKey(err) != "err.nf.attachment" {
		t.Errorf("нет вложения без принципала: %v", err)
	}
	if a, err := LoadAttachment(ctx, r, tasks, rights, 6); err != nil || a.ID != 6 {
		t.Errorf("чтение видимой: %+v %v", a, err)
	}
}
