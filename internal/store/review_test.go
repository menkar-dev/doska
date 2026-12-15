package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Писатели параллельно: под -race ловит гонки в Store, а итог проверяет, что
// мьютекс и транзакции не теряют записей.
func TestParallelWriters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.db")
	s, err := OpenFile(t, path, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	FreeStandardWorkflow(t, s)
	ctx := context.Background()
	root := Mk(t, s, "корень")
	const workers, each = 8, 15
	var wg sync.WaitGroup
	errs := make(chan error, workers*each*4)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				tk, err := s.Create(ctx, NewTask{Title: fmt.Sprintf("w%d-%d", w, i), Author: "w", BlockedBy: []int64{root}})
				if err != nil {
					errs <- err
					continue
				}
				st := "in_progress"
				if _, err := s.Update(ctx, tk.ID, Patch{Status: &st, Author: "w"}); err != nil {
					errs <- err
				}
				if _, err := s.Comment(ctx, tk.ID, "w", "готово"); err != nil {
					errs <- err
				}
				if _, err := s.List(ctx, Filter{}); err != nil {
					errs <- err
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if n := len(MustList(t, s, Filter{IncludeArchived: true})); n != workers*each+1 {
		t.Fatalf("задач %d, ждали %d", n, workers*each+1)
	}
	d, err := s.Detail(ctx, root)
	Must(t, err)
	if len(d.Relations.Blocks) != workers*each {
		t.Fatalf("корень блокирует %d, ждали %d", len(d.Relations.Blocks), workers*each)
	}
}

// Ранги под случайной нагрузкой: порядок совпадает с моделью, а ключи не
// длиннее rankMaxLen — длинные пересчитываются сразу.
func TestRankFuzzLengthBound(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	rnd := rand.New(rand.NewSource(7))
	var model []int64
	check := func(step int) {
		t.Helper()
		got := backlogIDs(t, s)
		if !equalIDs(got, model) {
			t.Fatalf("шаг %d: порядок %v, модель %v", step, got, model)
		}
		for _, x := range MustList(t, s, Filter{IncludeArchived: true}) {
			if len(x.Rank) > rankMaxLen {
				t.Fatalf("шаг %d: ранг #%d %q длиннее %d", step, x.ID, x.Rank, rankMaxLen)
			}
		}
	}
	for i := 0; i < 20; i++ {
		model = append(model, Mk(t, s, "x"))
	}
	for step := 0; step < 1500; step++ {
		switch r := rnd.Intn(10); {
		case r == 0:
			model = append(model, Mk(t, s, "x"))
		default:
			// Худший для дробных ключей случай — всё время в одно и то же место.
			i := rnd.Intn(len(model))
			j := 0
			if r < 5 {
				j = rnd.Intn(len(model))
			}
			if i == j {
				continue
			}
			id, target := model[i], model[j]
			before := rnd.Intn(2) == 0
			var err error
			if before {
				_, err = s.Move(ctx, id, target, 0, "fuzz")
			} else {
				_, err = s.Move(ctx, id, 0, target, "fuzz")
			}
			Must(t, err)
			rest := append(append([]int64{}, model[:i]...), model[i+1:]...)
			k := 0
			for rest[k] != target {
				k++
			}
			if !before {
				k++
			}
			model = append(rest[:k], append([]int64{id}, rest[k:]...)...)
		}
		check(step)
	}
	// Добавление в конец не растит ключ.
	s2 := NewTestStore(t)
	for i := 0; i < 2000; i++ {
		Mk(t, s2, "a")
	}
	for _, x := range MustList(t, s2, Filter{Backlog: true}) {
		if len(x.Rank) > 4 {
			t.Fatalf("после 2000 добавлений ключ %q", x.Rank)
		}
	}
}

func FuzzRankBetween(f *testing.F) {
	for _, seed := range [][2]string{{"", ""}, {"a", "b"}, {"a", "a1"}, {"az", "b"}, {"", "1"}, {"zz", ""}, {"i", "i01"}} {
		f.Add(seed[0], seed[1])
	}
	valid := regexp.MustCompile(`^[0-9a-z]*[1-9a-z]$`)
	f.Fuzz(func(t *testing.T, a, b string) {
		if (a != "" && !valid.MatchString(a)) || (b != "" && !valid.MatchString(b)) || (a != "" && b != "" && a >= b) {
			t.Skip()
		}
		k := rankBetween(a, b)
		if (a != "" && k <= a) || (b != "" && k >= b) || !valid.MatchString(k) {
			t.Fatalf("rankBetween(%q, %q) = %q", a, b, k)
		}
		if b == "" {
			if r := rankAfter(a); r <= a || !valid.MatchString(r) || len(r) > max(len(a), rankAppendWidth)+1 {
				t.Fatalf("rankAfter(%q) = %q", a, r)
			}
		}
	})
}

func TestSpacedRanks(t *testing.T) {
	for _, n := range []int{0, 1, 2, 7, 35, 36, 500, 5000} {
		keys := spacedRanks(n)
		for i, k := range keys {
			if k == "" || strings.HasSuffix(k, "0") || (i > 0 && keys[i-1] >= k) || len(k) > 4 {
				t.Fatalf("n=%d: ключ %d %q (пред. %q)", n, i, k, keys[max(i-1, 0)])
			}
		}
	}
}

func TestReopenFileDBAndNewerSchema(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	path := filepath.Join(t.TempDir(), "r.db")
	s, err := OpenFile(t, path, 0)
	Must(t, err)
	a := Mk(t, s, "переживёт перезапуск", WithPoints(3))
	b := Mk(t, s, "b")
	Must(t, s.Link(context.Background(), b, "blocked_by", a, "t"))
	s.Close()

	s, err = OpenFile(t, path, 0)
	Must(t, err)
	got, err := s.Get(context.Background(), b)
	Must(t, err)
	if len(got.OpenBlockers) != 1 || got.OpenBlockers[0] != a {
		t.Fatalf("после перезапуска: %+v", got)
	}
	_, err = s.DB.Exec(`PRAGMA user_version = 99`)
	Must(t, err)
	s.Close()

	if _, err := OpenFile(t, path, 0); !errors.Is(err, ErrNewerSchema) {
		t.Fatalf("база новее бинаря должна не открыться: %v", err)
	}
}

// Перенос с первой схемы: данные на месте, CHECK действуют.
func TestMigrationFromFirstSchema(t *testing.T) {
	SkipPG(t, "миграции схемы SQLite v1..v25 и файл базы")
	path := filepath.Join(t.TempDir(), "v1.db")
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=foreign_keys(1)")
	Must(t, err)
	_, err = db.Exec(migrations[0].sql + `;
		INSERT INTO tasks (id, title, status, project, priority, rank, created_at, updated_at, points)
			VALUES (1, 'старая', 'todo', 'infra', 1, 'i', 'x', 'x', 5), (2, 'вторая', 'done', 'infra', 2, 'j', 'x', 'x', NULL);
		INSERT INTO task_tags VALUES (1, 'push');
		INSERT INTO task_links (kind, src, dst, created_at) VALUES ('blocks', 2, 1, 'x');
		INSERT INTO entries (task_id, kind, author, text, at) VALUES (1, 'event', 'a', 'создана', 'x');
		PRAGMA user_version = 1;`)
	Must(t, err)
	db.Close()

	s, err := OpenFile(t, path, 0)
	Must(t, err)
	defer s.Close()
	d, err := s.Detail(context.Background(), 1)
	Must(t, err)
	if d.Title != "старая" || len(d.Tags) != 1 || len(d.Relations.BlockedBy) != 1 || len(d.Log) != 1 || *d.Points != 5 {
		t.Fatalf("после миграции: %+v", d)
	}
	for _, bad := range []string{
		`UPDATE tasks SET priority = 7 WHERE id = 1`,
		`UPDATE tasks SET points = 4 WHERE id = 1`,
		`UPDATE tasks SET title = '  ' WHERE id = 1`,
		`UPDATE tasks SET due = '2026-13-45' WHERE id = 1`,
		`UPDATE tasks SET rank = 'a0' WHERE id = 1`,
		`INSERT INTO entries (task_id, kind, author, text, at) VALUES (1, 'gossip', 'a', 't', 'x')`,
		`INSERT INTO task_links (kind, src, dst, created_at) VALUES ('relates_to', 2, 1, 'x')`,
	} {
		if _, err := s.DB.Exec(bad); err == nil {
			t.Errorf("CHECK пропустил: %s", bad)
		}
	}
}

func TestBlockerEventsOnUnlinkAndReopen(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	clock := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { clock = clock.Add(time.Second); return clock }
	x := Mk(t, s, "блокер")
	open := Mk(t, s, "ждёт")
	shut := Mk(t, s, "уже закрыта")
	Must(t, s.Link(ctx, open, "blocked_by", x, "t"))
	Must(t, s.Link(ctx, shut, "blocked_by", x, "t"))
	SetStatus(t, s, x, "done")
	SetStatus(t, s, shut, "cancelled")
	before, _ := s.Get(ctx, open)
	shutLog := LogText(t, s, shut)
	SetStatus(t, s, x, "in_progress")
	after, _ := s.Get(ctx, open)
	if !strings.Contains(LogText(t, s, open), "Blocker #1 «блокер» reopened") || after.UpdatedAt == before.UpdatedAt {
		t.Fatalf("переоткрытие: событие и updated_at (%s → %s)\n%s", before.UpdatedAt, after.UpdatedAt, LogText(t, s, open))
	}
	if LogText(t, s, shut) != shutLog {
		t.Fatalf("закрытой задаче написали о блокере:\n%s", LogText(t, s, shut))
	}
	Must(t, s.Unlink(ctx, open, "blocked_by", x, "t"))
	l := LogText(t, s, open)
	if !strings.Contains(l, "Link removed: blocked by #1") || !strings.Contains(l, "No blockers left. The status was not changed") {
		t.Fatalf("снятие связи:\n%s", l)
	}
	if !strings.Contains(LogText(t, s, x), "Link removed: blocks #2") {
		t.Fatal("снятие не записано блокеру")
	}
	shutLog = LogText(t, s, shut)
	Must(t, s.Unlink(ctx, shut, "blocked_by", x, "t"))
	if added := strings.TrimPrefix(LogText(t, s, shut), shutLog); strings.Contains(added, "No blockers left") {
		t.Fatalf("закрытой задаче при снятии связи — «блокеров не осталось»: %s", added)
	}
}

func TestDuplicatesAndBacklogMoveRules(t *testing.T) {
	s := NewTestStore(t)
	ctx := context.Background()
	a, b, c := Mk(t, s, "a"), Mk(t, s, "b"), Mk(t, s, "c", WithStatus("in_progress"))
	Must(t, s.Link(ctx, a, "duplicates", b, "t"))
	if err := s.Link(ctx, b, "duplicates", a, "t"); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("взаимный дубликат: %v", err)
	}
	if err := s.Link(ctx, a, "duplicated_by", b, "t"); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("взаимный дубликат обратным именем: %v", err)
	}
	if _, err := s.Move(ctx, c, a, 0, "t"); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("перенос задачи не из бэклога: %v", err)
	}
	if _, err := s.Move(ctx, a, c, 0, "t"); !errors.Is(err, i18n.ErrInvalid) {
		t.Fatalf("перенос относительно задачи не из бэклога: %v", err)
	}
}
