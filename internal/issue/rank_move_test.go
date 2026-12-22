package issue

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// rankTx — ранги бэклога в памяти: перенос решается без базы.
type rankTx struct {
	Tx
	tasks  map[int64]*State
	ranks  map[int64]string
	calls  []string
	events []*EntryAppended
}

func (f *rankTx) Current(ctx context.Context, id int64) (*State, error) {
	if t := f.tasks[id]; t != nil {
		c := *t
		c.Rank = f.ranks[id]
		return &c, nil
	}
	return nil, errNoTask
}

var errNoTask = fmt.Errorf("нет задачи")

func (f *rankTx) TaskLabel(ctx context.Context, id int64) string { return fmt.Sprintf("T-%d", id) }
func (f *rankTx) Author(a string) string                         { return a }
func (f *rankTx) Emit(ctx context.Context, e Event) error {
	f.events = append(f.events, e.(*EntryAppended))
	return nil
}
func (f *rankTx) Rebalance(ctx context.Context) error {
	f.calls = append(f.calls, "rebalance")
	return nil
}
func (f *rankTx) SetRank(ctx context.Context, id int64, r string) error {
	f.ranks[id] = r
	f.calls = append(f.calls, fmt.Sprintf("rank %d %s", id, r))
	return nil
}

// NeighborRank — как у хранилища: ближайший ранг ниже или выше среди остальных задач.
func (f *rankTx) NeighborRank(ctx context.Context, rank string, except int64, below bool) (string, error) {
	best := ""
	for id, r := range f.ranks {
		if id == except {
			continue
		}
		switch {
		case below && r < rank && r > best:
			best = r
		case !below && r > rank && (best == "" || r < best):
			best = r
		}
	}
	return best, nil
}

type rankRepo struct {
	Repo
	tx      *rankTx
	checked []int64
}

func (r *rankRepo) CheckIDs(_ context.Context, _ []string, ids ...int64) error {
	r.checked = ids
	return nil
}
func (r *rankRepo) Write(_ context.Context, fn func(Tx) error) error { return fn(r.tx) }

func newRankRepo() *rankRepo {
	tx := &rankTx{tasks: map[int64]*State{}, ranks: map[int64]string{}}
	for i, r := range []string{"h", "i", "j", "k"} {
		id := int64(i + 1)
		tx.tasks[id] = &State{ID: id, Category: "backlog", StatusLabel: "Backlog", Project: "p"}
		tx.ranks[id] = r
	}
	tx.tasks[5] = &State{ID: 5, Category: "active", StatusLabel: "In Progress"}
	tx.ranks[5] = "l"
	tx.tasks[6] = &State{ID: 6, Category: "backlog", StatusLabel: "Backlog", Project: "old", ProjectArchived: true}
	tx.ranks[6] = "m"
	return &rankRepo{tx: tx}
}

func TestMoveInBacklog(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name          string
		id, bef, aft  int64
		key           string
		rankBetweenOf [2]string // между какими ключами встал новый
	}{
		{"перед соседом", 3, 2, 0, "", [2]string{"h", "i"}},
		{"после соседа", 1, 0, 2, "", [2]string{"i", "j"}},
		{"в голову", 4, 1, 0, "", [2]string{"", "h"}},
		{"в хвост из бэклога", 1, 0, 6, "", [2]string{"m", ""}},
		{"оба сразу", 1, 2, 3, "err.rank.before_after", [2]string{}},
		{"ни одного", 1, 0, 0, "err.rank.before_after", [2]string{}},
		{"сам на себя", 1, 1, 0, "err.rank.self", [2]string{}},
		{"не из бэклога", 5, 1, 0, "err.rank.not_backlog", [2]string{}},
		{"цель не из бэклога", 1, 5, 0, "err.rank.not_backlog", [2]string{}},
		{"проект в архиве", 6, 1, 0, "err.rank.archived", [2]string{}},
		{"нет задачи", 99, 1, 0, "", [2]string{}},
	} {
		r := newRankRepo()
		err := MoveInBacklog(ctx, r, c.id, c.bef, c.aft, "a")
		if c.name == "нет задачи" {
			if err == nil {
				t.Errorf("%s: ждали отказ", c.name)
			}
			continue
		}
		if errKey(err) != c.key {
			t.Errorf("%s: отказ %q, ждали %q", c.name, errKey(err), c.key)
			continue
		}
		if len(r.checked) != 3 || r.checked[0] != c.id {
			t.Errorf("%s: права проверены не на (id, before, after): %v", c.name, r.checked)
		}
		if c.key != "" {
			if len(r.tx.calls) != 0 || len(r.tx.events) != 0 {
				t.Errorf("%s: записи при отказе: %v", c.name, r.tx.calls)
			}
			continue
		}
		got := r.tx.ranks[c.id]
		lo, hi := c.rankBetweenOf[0], c.rankBetweenOf[1]
		if got <= lo || hi != "" && got >= hi {
			t.Errorf("%s: ранг %q не между %q и %q", c.name, got, lo, hi)
		}
		if len(r.tx.events) != 1 || r.tx.events[0].Task != c.id || r.tx.events[0].Touch {
			t.Errorf("%s: событие %+v", c.name, r.tx.events)
		}
	}
}

// Ключ длиннее предела пересчитывает ранги той же единицей работы, а короткий — нет.
func TestMoveInBacklogRebalancesOnOverflow(t *testing.T) {
	r := newRankRepo()
	r.tx.ranks[1] = "m" + strings.Repeat("z", 15)
	r.tx.ranks[2] = "n"
	if err := MoveInBacklog(context.Background(), r, 3, 0, 1, "a"); err != nil {
		t.Fatal(err)
	}
	if n := len(r.tx.calls); n != 2 || r.tx.calls[1] != "rebalance" || len(r.tx.ranks[3]) <= RankMaxLen {
		t.Errorf("ждали ключ длиннее %d и пересчёт: %v, ключ %q", RankMaxLen, r.tx.calls, r.tx.ranks[3])
	}
	r = newRankRepo()
	if err := MoveInBacklog(context.Background(), r, 3, 2, 0, "a"); err != nil || len(r.tx.calls) != 1 {
		t.Errorf("короткий ключ не пересчитывает: %v %v", r.tx.calls, err)
	}
}
