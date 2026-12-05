package main

import (
	"context"
	"errors"
	"math/rand"
	"sort"
	"strings"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := openMem(t, 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	// Проекты — сущности: тестам хватает одного, «infra».
	if _, err := s.CreateProject(context.Background(), ProjectInput{Key: "infra", Author: "test"}); err != nil {
		t.Fatal(err)
	}
	return s
}

func mk(t *testing.T, s *Store, title string, opts ...func(*NewTask)) int64 {
	t.Helper()
	n := NewTask{Title: title, Author: "test"}
	for _, o := range opts {
		o(&n)
	}
	want := n.Status
	n.Status = ""
	task, err := s.Create(context.Background(), n)
	if err != nil {
		t.Fatal(err)
	}
	if want != "" && want != task.Status {
		if _, err := s.Update(context.Background(), task.ID, Patch{Status: &want, Author: "test"}); err != nil {
			t.Fatal(err)
		}
	}
	return task.ID
}

func withPoints(p int) func(*NewTask) { return func(n *NewTask) { n.Points = &p } }

// withStatus — задача в статусе st: заводится в бэклог (иначе нельзя) и
// переводится обычным переходом (см. mk).
func withStatus(st string) func(*NewTask) { return func(n *NewTask) { n.Status = st } }

func setStatus(t *testing.T, s *Store, id int64, st string) {
	t.Helper()
	if _, err := s.Update(context.Background(), id, Patch{Status: &st, Author: "test"}); err != nil {
		t.Fatal(err)
	}
}

func logText(t *testing.T, s *Store, id int64) string {
	t.Helper()
	d, err := s.Detail(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range d.Log {
		b.WriteString(e.Text + "\n")
	}
	return b.String()
}

func TestRankBetweenKeepsOrder(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	keys := []string{rankBetween("", "")}
	for i := 0; i < 2000; i++ {
		pos := rnd.Intn(len(keys) + 1)
		a, b := "", ""
		if pos > 0 {
			a = keys[pos-1]
		}
		if pos < len(keys) {
			b = keys[pos]
		}
		k := rankBetween(a, b)
		if (a != "" && k <= a) || (b != "" && k >= b) {
			t.Fatalf("rankBetween(%q,%q)=%q вне интервала", a, b, k)
		}
		if strings.HasSuffix(k, "0") {
			t.Fatalf("ключ %q кончается нулём", k)
		}
		keys = append(keys[:pos], append([]string{k}, keys[pos:]...)...)
	}
	if !sort.StringsAreSorted(keys) {
		t.Fatal("ключи не по порядку")
	}
	// Худший случай — всё время вставлять в начало: ключи растут, но не ломаются.
	k := "i"
	for i := 0; i < 500; i++ {
		n := rankBetween("", k)
		if n >= k {
			t.Fatalf("%q >= %q", n, k)
		}
		k = n
	}
}

func backlogIDs(t *testing.T, s *Store) []int64 {
	t.Helper()
	list, err := s.List(context.Background(), Filter{Backlog: true})
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, x := range list {
		ids = append(ids, x.ID)
	}
	return ids
}

func TestMoveWritesOneRow(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	var ids []int64
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		ids = append(ids, mk(t, s, n))
	}
	before := map[int64]string{}
	for _, x := range mustList(t, s, Filter{Backlog: true}) {
		before[x.ID] = x.Rank
	}
	if _, err := s.Move(ctx, ids[4], ids[0], 0, "владелец"); err != nil { // e перед a
		t.Fatal(err)
	}
	if _, err := s.Move(ctx, ids[1], 0, ids[3], "владелец"); err != nil { // b после d
		t.Fatal(err)
	}
	got := backlogIDs(t, s)
	want := []int64{ids[4], ids[0], ids[2], ids[3], ids[1]}
	if !equalIDs(got, want) {
		t.Fatalf("порядок %v, ждали %v", got, want)
	}
	for _, x := range mustList(t, s, Filter{Backlog: true}) {
		if x.ID != ids[4] && x.ID != ids[1] && x.Rank != before[x.ID] {
			t.Fatalf("у #%d поменялся ранг: %s → %s — перенос не должен трогать соседей", x.ID, before[x.ID], x.Rank)
		}
	}
	// Ставим в самый конец и обратно в середину — и сотню раз между одной парой.
	for i := 0; i < 100; i++ {
		if _, err := s.Move(ctx, ids[2], ids[3], 0, "test"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Move(ctx, ids[3], ids[2], 0, "test"); err != nil {
			t.Fatal(err)
		}
	}
	got = backlogIDs(t, s)
	if got[2] != ids[3] || got[3] != ids[2] {
		t.Fatalf("после качелей %v", got)
	}
	if _, err := s.Move(ctx, ids[0], 0, 0, "test"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("без before/after: %v", err)
	}
	if _, err := s.Move(ctx, ids[0], ids[0], 0, "test"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("относительно себя: %v", err)
	}
	if !strings.Contains(logText(t, s, ids[4]), "перемещена перед #1") {
		t.Fatal("перенос не попал в журнал")
	}
}

func mustList(t *testing.T, s *Store, f Filter) []*Task {
	t.Helper()
	l, err := s.List(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func equalIDs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestBlocksCycleRefused(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	a, b, c := mk(t, s, "a"), mk(t, s, "b"), mk(t, s, "c")
	if err := s.Link(ctx, a, "blocks", b, "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.Link(ctx, c, "blocked_by", b, "test"); err != nil { // b блокирует c
		t.Fatal(err)
	}
	if err := s.Link(ctx, c, "blocks", a, "test"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("c→a замыкает цикл a→b→c, а получили %v", err)
	}
	if err := s.Link(ctx, b, "blocks", a, "test"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("прямой цикл b→a: %v", err)
	}
	if err := s.Link(ctx, a, "blocks", a, "test"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("связь с собой: %v", err)
	}
	// relates_to не направленная, цикла в ней не бывает.
	if err := s.Link(ctx, c, "relates_to", a, "test"); err != nil {
		t.Fatal(err)
	}
	if err := s.Link(ctx, 999, "blocks", a, "test"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("несуществующая задача: %v", err)
	}
}

func TestLinkStoredOnceShownBothSides(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	a, b, epic, d := mk(t, s, "a"), mk(t, s, "b"), mk(t, s, "epic"), mk(t, s, "dup")
	must(t, s.Link(ctx, a, "blocks", b, "test"))
	must(t, s.Link(ctx, b, "blocked_by", a, "test")) // то же самое с другой стороны — не вторая связь
	must(t, s.Link(ctx, a, "subtask_of", epic, "test"))
	must(t, s.Link(ctx, d, "duplicates", b, "test"))
	must(t, s.Link(ctx, b, "relates_to", epic, "test"))
	must(t, s.Link(ctx, epic, "relates_to", b, "test")) // relates_to симметрична

	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM task_links`).Scan(&n)
	if n != 4 {
		t.Fatalf("связей в базе %d, ждали 4", n)
	}
	da, _ := s.Detail(ctx, a)
	db, _ := s.Detail(ctx, b)
	de, _ := s.Detail(ctx, epic)
	dd, _ := s.Detail(ctx, d)
	if len(da.Relations.Blocks) != 1 || da.Relations.Blocks[0].ID != b {
		t.Fatalf("a.blocks = %+v", da.Relations.Blocks)
	}
	if len(db.Relations.BlockedBy) != 1 || db.Relations.BlockedBy[0].ID != a {
		t.Fatalf("b.blocked_by = %+v", db.Relations.BlockedBy)
	}
	if da.Relations.Parent == nil || da.Relations.Parent.ID != epic {
		t.Fatalf("a.parent = %+v", da.Relations.Parent)
	}
	if len(de.Relations.Subtasks) != 1 || de.Relations.Subtasks[0].ID != a {
		t.Fatalf("epic.subtasks = %+v", de.Relations.Subtasks)
	}
	if len(dd.Relations.Duplicates) != 1 || len(db.Relations.DuplicatedBy) != 1 {
		t.Fatal("duplicates не видна с обеих сторон")
	}
	if len(db.Relations.RelatesTo) != 1 || len(de.Relations.RelatesTo) != 1 {
		t.Fatal("relates_to не видна с обеих сторон")
	}
	if !equalIDs(db.OpenBlockers, []int64{a}) {
		t.Fatalf("b.open_blockers = %v", db.OpenBlockers)
	}
	if !strings.Contains(logText(t, s, b), "заблокирована задачей #1") || !strings.Contains(logText(t, s, a), "блокирует #2") {
		t.Fatal("событие связи не записано на обеих сторонах")
	}
	// Снятие обратным именем снимает ту же связь.
	must(t, s.Unlink(ctx, b, "blocked_by", a, "test"))
	db, _ = s.Detail(ctx, b)
	if len(db.Relations.BlockedBy) != 0 || len(db.OpenBlockers) != 0 {
		t.Fatal("связь не снялась")
	}
	if !strings.Contains(logText(t, s, b), "Блокеров не осталось") {
		t.Fatal("снятие последнего блокера не записано")
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestLastBlockerDoneLogsEventKeepsStatus(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	x, y := mk(t, s, "блокер x"), mk(t, s, "блокер y")
	b := mk(t, s, "ждёт", withStatus("waiting_owner"))
	must(t, s.Link(ctx, b, "blocked_by", x, "test"))
	must(t, s.Link(ctx, b, "blocked_by", y, "test"))

	if l := mustList(t, s, Filter{HasOpenBlockers: true}); len(l) != 1 || l[0].ID != b {
		t.Fatalf("has_open_blockers: %v", l)
	}
	setStatus(t, s, x, "done")
	log1 := logText(t, s, b)
	if !strings.Contains(log1, "Блокер #1 «блокер x» закрыт; ещё открыты: #2 «блокер y»") {
		t.Fatalf("после первого блокера журнал:\n%s", log1)
	}
	if strings.Contains(log1, "Unblocked") {
		t.Fatal("рано сообщили, что блокеров нет")
	}
	setStatus(t, s, y, "cancelled") // отменённый блокер — тоже не блокер
	log2 := logText(t, s, b)
	if !strings.Contains(log2, "Unblocked: #2 блокер y is Won't Do") {
		t.Fatalf("после последнего блокера журнал:\n%s", log2)
	}
	got, _ := s.Get(ctx, b)
	if got.Status != "waiting_owner" {
		t.Fatalf("статус сменился сам: %s", got.Status)
	}
	if len(got.OpenBlockers) != 0 {
		t.Fatalf("open_blockers = %v", got.OpenBlockers)
	}
	if l := mustList(t, s, Filter{HasOpenBlockers: true}); len(l) != 0 {
		t.Fatal("has_open_blockers всё ещё находит задачу")
	}
	if l := mustList(t, s, Filter{Blocked: true}); len(l) != 0 {
		t.Fatal("blocked=true: блокеров не осталось, маркера нет")
	}
	setStatus(t, s, x, "in_progress")
	if !strings.Contains(logText(t, s, b), "Блокер #1 «блокер x» снова открыт") {
		t.Fatal("переоткрытие блокера не записано")
	}
	if l := mustList(t, s, Filter{Blocked: true}); len(l) != 1 || l[0].ID != b {
		t.Fatal("переоткрытый блокер вернул маркер")
	}
}

func TestSubtaskRollupAndHierarchy(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	epic := mk(t, s, "эпик")
	a := mk(t, s, "a", withPoints(3))
	b := mk(t, s, "b", withPoints(5))
	c := mk(t, s, "c")
	z := mk(t, s, "отменённая", withPoints(8))
	for _, id := range []int64{a, b, c, z} {
		must(t, s.Link(ctx, epic, "parent_of", id, "test"))
	}
	setStatus(t, s, a, "done")
	setStatus(t, s, z, "cancelled")
	e, _ := s.Get(ctx, epic)
	want := Rollup{Total: 3, Done: 1, Points: 8, DonePoints: 3, Unestimated: 1}
	if e.Subtasks == nil || *e.Subtasks != want {
		t.Fatalf("сводка %+v, ждали %+v", e.Subtasks, want)
	}
	if l := mustList(t, s, Filter{Parent: epic}); len(l) != 4 {
		t.Fatalf("parent=epic: %d задач", len(l))
	}
	other := mk(t, s, "другой эпик")
	if err := s.Link(ctx, b, "subtask_of", other, "test"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("второй родитель: %v", err)
	}
	if err := s.Link(ctx, a, "parent_of", epic, "test"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("цикл в иерархии: %v", err)
	}
	// Эпик без своей оценки не считается неоценённым — у него сумма подзадач.
	un := mustList(t, s, Filter{Unestimated: true})
	for _, x := range un {
		if x.ID == epic {
			t.Fatal("эпик попал в «без оценки»")
		}
	}
	sum, err := s.Summary(ctx, false)
	must(t, err)
	// Открыты: b(5), c(—), другой эпик(—), эпик(—); a done, z cancelled.
	if sum.Remaining != 5 || sum.Unestimated != 2 || sum.PointsByStatus["done"] != 3 {
		t.Fatalf("сводка бэклога %+v", sum)
	}
}

func TestUpdateLogsFieldsAndRules(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	id := mk(t, s, "задача")
	p1, pts, val := "P1", 5, 4
	tags := []string{"Push, tests", "#push"}
	tk, err := s.Update(ctx, id, Patch{Priority: &p1, Points: &pts, Value: &val, Tags: &tags, Author: "seed", Reason: "оценка агента", CreateLabels: true})
	must(t, err)
	if tk.Priority != 1 || *tk.Points != 5 || tk.Score == nil || *tk.Score != 0.8 || strings.Join(tk.Tags, ",") != "push,tests" {
		t.Fatalf("после правки %+v", tk)
	}
	l := logText(t, s, id)
	for _, want := range []string{"Приоритет: P2 → P1 (оценка агента)", "Оценка, SP: — → 5 (оценка агента)", "Метки: — → push, tests"} {
		if !strings.Contains(l, want) {
			t.Fatalf("в журнале нет %q:\n%s", want, l)
		}
	}
	bad := 4
	if _, err := s.Update(ctx, id, Patch{Points: &bad}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("4 SP не из шкалы: %v", err)
	}
	// Пустая правка не пишет в журнал.
	before := strings.Count(logText(t, s, id), "\n")
	_, err = s.Update(ctx, id, Patch{Priority: &p1})
	must(t, err)
	if strings.Count(logText(t, s, id), "\n") != before {
		t.Fatal("правка без изменений попала в журнал")
	}
	st := "done"
	tk, err = s.Update(ctx, id, Patch{Status: &st, Comment: "сделано, коммит abc123"})
	must(t, err)
	if tk.DoneAt == "" {
		t.Fatal("done_at не проставлен")
	}
	st = "in_progress"
	tk, _ = s.Update(ctx, id, Patch{Status: &st})
	if tk.DoneAt != "" {
		t.Fatal("done_at не снят при переоткрытии")
	}
}

func TestListFiltersAndArchive(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	old := mk(t, s, "старое", withStatus("done"))
	clock = clock.Add(10 * 24 * time.Hour)
	fresh := mk(t, s, "свежее", withStatus("done"))
	agent := mk(t, s, "Ищи Меня по-русски", func(n *NewTask) { n.Assignee = "claude"; n.Due = "2026-12-05"; n.Project = "infra" })
	mine := mk(t, s, "моё", func(n *NewTask) { n.Assignee = "owner" })

	ids := func(f Filter) []int64 {
		var out []int64
		for _, x := range mustList(t, s, f) {
			out = append(out, x.ID)
		}
		sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
		return out
	}
	if got := ids(Filter{Status: []string{"done"}}); !equalIDs(got, []int64{fresh}) {
		t.Fatalf("архив не скрыт: %v", got)
	}
	if got := ids(Filter{Status: []string{"done"}, IncludeArchived: true}); !equalIDs(got, []int64{old, fresh}) {
		t.Fatalf("с архивом: %v", got)
	}
	if got := ids(Filter{Q: "меня ПО-РУССКИ"}); !equalIDs(got, []int64{agent}) {
		t.Fatalf("поиск без учёта регистра: %v", got)
	}
	if got := ids(Filter{Q: "#2"}); !equalIDs(got, []int64{fresh}) {
		t.Fatalf("поиск по номеру: %v", got)
	}
	if got := ids(Filter{Assignee: "mine"}); !equalIDs(got, []int64{mine}) {
		t.Fatalf("мои: %v", got)
	}
	if got := ids(Filter{Assignee: "agents"}); !equalIDs(got, []int64{agent}) {
		t.Fatalf("агентов: %v", got)
	}
	if got := ids(Filter{DueBefore: "2026-12-31", Project: "infra"}); !equalIDs(got, []int64{agent}) {
		t.Fatalf("due_before: %v", got)
	}
	tk, _ := s.Get(ctx, agent)
	if !tk.Overdue {
		t.Fatal("срок 05.12 при часах 11.12 — просрочено")
	}
	if _, err := s.List(ctx, Filter{Sort: "nonsense"}); !errors.Is(err, ErrInvalid) {
		t.Fatal("неизвестная сортировка должна быть 400")
	}
}

// freeStandardWorkflow — фикстура: процесс №1 без переходов («свободный»), как был до DOSKA-144.
// Тесты, которым переходы не нужны, не должны ходить по графу «Standard»; тесты самого графа
// открывают доску через openMemSeeded. Правила сервера это не ослабляет — меняются только данные теста.
func freeStandardWorkflow(t testing.TB, s *Store) {
	t.Helper()
	if _, err := s.db.Exec(`DELETE FROM workflow_transitions WHERE workflow_id = 1`); err != nil {
		t.Fatal(err)
	}
}

// legacyStandardWorkflow — фикстура браузерных тестов: «Standard» как до DOSKA-144, шесть статусов без
// переходов. Колонки общей доски берут цвет и порядок первого процесса, и тесты, которые заводят свои
// процессы с ключами ready/review/qa, не должны упираться в одноимённые статусы процесса по умолчанию.
func legacyStandardWorkflow(t testing.TB, s *Store) {
	t.Helper()
	freeStandardWorkflow(t, s)
	if _, err := s.db.Exec(`DELETE FROM workflow_statuses WHERE workflow_id = 1 AND key IN ('ready', 'review', 'qa')`); err != nil {
		t.Fatal(err)
	}
}
