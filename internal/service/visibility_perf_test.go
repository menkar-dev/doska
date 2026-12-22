package service

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// Цена условия видимости на 50 000 задач: доска и поиск не дороже чтения без фильтра на 20 %. Те же строки в обоих
// случаях — скрытый проект пуст. Замер шумит, поэтому не в обычном прогоне: DOSKA_PERF=1.
func TestVisibilityFilterCost(t *testing.T) {
	if os.Getenv("DOSKA_PERF") == "" {
		t.Skip("замер по требованию: DOSKA_PERF=1")
	}
	s := store.NewTestStore(t)
	ctx := context.Background()
	roles := map[string]string{"infra": store.RoleEditor}
	store.Mk(t, s, "word", func(n *store.NewTask) { n.Project = "infra" })
	for i := range 9 {
		p := fmt.Sprintf("p%d", i)
		store.Must(t, store.ErrOnly(s.CreateProject(ctx, store.ProjectInput{Key: p, Author: "test"})))
		if i == 8 {
			break // последний пуст и скрыт
		}
		roles[p] = store.RoleEditor
		store.Mk(t, s, "word", func(n *store.NewTask) { n.Project = p })
	}
	cols, err := store.StringList(ctx, s.DB, `SELECT name FROM pragma_table_info('tasks') WHERE name <> 'id'`)
	store.Must(t, err)
	vals := slices.Clone(cols)
	vals[slices.Index(cols, "seq")] = "seq + (SELECT MAX(seq) FROM tasks)"
	vals[slices.Index(cols, "rank")] = "'r' || lower(hex(randomblob(8))) || '1'"
	n := 9
	for ; n < 50_000; n *= 2 {
		store.Must(t, store.ErrOnly(s.DB.ExecContext(ctx, `INSERT INTO tasks (`+strings.Join(cols, ", ")+`) SELECT `+strings.Join(vals, ", ")+` FROM tasks`)))
	}
	store.Must(t, store.ErrOnly(s.DB.ExecContext(ctx, `UPDATE tasks SET title = 'rarity', search = 'rarity' WHERE id = (SELECT MAX(id) FROM tasks)`)))
	store.Must(t, store.ErrOnly(s.DB.ExecContext(ctx, `ANALYZE`)))
	some := issue.WithPrincipal(ctx, &issue.Principal{Name: "alice", Roles: roles})
	svc := New(s)
	read := func(f store.Filter) func(context.Context) int {
		return func(ctx context.Context) int {
			ts, err := svc.Tasks().List(ctx, f)
			store.Must(t, err)
			return len(ts)
		}
	}
	for name, run := range map[string]func(context.Context) int{
		"доска": read(store.Filter{Limit: 500, Sort: "rank"}),
		"поиск": read(store.Filter{Limit: 50, JQL: "text ~ word AND priority = P2 ORDER BY created DESC"}),
		// совпадение одно — просматриваются все задачи
		"поиск редкого": read(store.Filter{Limit: 50, JQL: "text ~ rarity"}),
		"проект":        read(store.Filter{Limit: 500, JQL: "project = p1"}),
	} {
		run(ctx)         // прогрев
		const batch = 10 // одно чтение короче шага часов и шума соседей
		var all, vis []time.Duration
		for range 15 {
			for _, c := range []struct {
				ctx context.Context
				to  *[]time.Duration
			}{{ctx, &all}, {some, &vis}} {
				at := time.Now()
				for range batch {
					if run(c.ctx) == 0 {
						t.Fatalf("%s: пусто", name)
					}
				}
				*c.to = append(*c.to, time.Since(at)/batch)
			}
		}
		slices.Sort(all)
		slices.Sort(vis)
		a, v := all[len(all)/2], vis[len(vis)/2]
		t.Logf("%s, %d задач: без фильтра %v, с фильтром %v (%+.0f%%)", name, n, a, v, 100*(float64(v)/float64(a)-1))
		if float64(v) > 1.2*float64(a) {
			t.Errorf("%s: фильтр дороже 20 %%: %v против %v", name, v, a)
		}
	}
}
