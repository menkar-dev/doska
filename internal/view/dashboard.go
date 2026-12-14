package view

import (
	"context"
	"sort"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
)

// Дашборд: мои задачи, ждут меня, блокеры, идущие спринты и
// ближайшие релизы. «Я» — владелец или агент по имени; проекты в архиве
// не показываются.

// WaitingTask — задача, которая ждёт меня, и почему.
type WaitingTask struct {
	Task   *store.Task `json:"task"`
	Reason string      `json:"reason"`
	// Blocks — ключи моих задач, которых ждёт эта; интерфейс строит подпись сам, по языку.
	Blocks []string `json:"-"`
}

// DashCount — счётчик дашборда: сколько открытых задач в работе, в очереди (To Do),
// ждут, в бэклоге. «В работе» — только то, что правда делают: категория active без
// флага очереди.
type DashCount struct {
	Key   string `json:"key"` // active | queue | waiting | backlog
	Label string `json:"label"`
	N     int    `json:"n"`
}

// DashCountKeys — порядок счётчиков.
var DashCountKeys = []struct{ Key, I18n string }{
	{"active", "dash.count.active"},
	{queueCat, "dash.count.queue"},
	{"waiting", "dash.count.waiting"},
	{"backlog", "dash.count.backlog"},
	{"blocked", "dash.count.blocked"}, // не вид, а маркер: считается по открытым блокерам и пересекается с остальными
}

// dashKey — куда задача идёт в счётчиках: очередь отдельно от работы.
func dashKey(t *store.Task) string {
	if t.Category == "active" && t.Queue {
		return queueCat
	}
	return t.Category
}

func dashCounts(n map[string]int) []DashCount {
	out := make([]DashCount, 0, len(DashCountKeys))
	for _, k := range DashCountKeys {
		out = append(out, DashCount{Key: k.Key, Label: i18n.Tr(i18n.DefaultLng, "api."+k.I18n), N: n[k.Key]})
	}
	return out
}

// BlockerTask — открытая задача, которая держит другие открытые.
type BlockerTask struct {
	Task    *store.Task `json:"task"`
	Blocked []int64     `json:"blocked"` // кого держит
}

type Dashboard struct {
	Who           string                `json:"who"`
	Mine          []*store.Task         `json:"mine"`
	MineTotal     int                   `json:"mine_total"`
	WaitingTotal  int                   `json:"waiting_total"`
	BlockersTotal int                   `json:"blockers_total"`
	WaitingOnMe   []WaitingTask         `json:"waiting_on_me"`
	Blockers      []BlockerTask         `json:"blockers"`
	MineCounts    []DashCount           `json:"mine_counts"`  // мои открытые по видам
	BoardCounts   []DashCount           `json:"board_counts"` // все открытые неархивных проектов
	Sprints       []*service.SprintDTO  `json:"active_sprints"`
	Releases      []*service.VersionDTO `json:"next_releases"`
	Names         map[string]string     `json:"-"` // проект → имя, для интерфейса
}

const dashLimit = 30

// Dashboard — сводка для who ("" — владелец).
func DashboardOf(ctx context.Context, s *store.Store, svc *service.Service, who string) (*Dashboard, error) {
	who = store.NormAssignee(store.WhoFor(ctx, who))
	switch strings.ToLower(who) {
	case "", "mine":
		who = store.Owner
	case "agents", "none":
		return nil, i18n.Invalid("err.dashboard.assignee", who)
	}
	d := &Dashboard{Who: who, Mine: []*store.Task{}, WaitingOnMe: []WaitingTask{}, Blockers: []BlockerTask{}, Sprints: []*service.SprintDTO{},
		Releases: []*service.VersionDTO{}, Names: map[string]string{}}
	assignee := who
	if who == store.Owner {
		assignee = "mine"
	}
	open := []string{"backlog", "active", "waiting"}
	mine, err := s.List(ctx, store.Filter{Assignee: assignee, Category: open, Sort: "priority"})
	if err != nil {
		return nil, err
	}
	d.MineTotal = len(mine)
	myOpen := map[int64]string{} // моя открытая → её ключ
	mineN := map[string]int{}
	for _, t := range mine {
		myOpen[t.ID] = t.Handle()
		mineN[dashKey(t)]++
		if len(t.OpenBlockers) > 0 {
			mineN["blocked"]++
		}
	}
	d.MineCounts = dashCounts(mineN)
	// Сначала в работе, потом готовые к работе, ждущие и бэклог; внутри — как
	// отсортировал List.
	rank := map[string]int{"active": 0, queueCat: 1, "waiting": 2, "backlog": 3}
	sort.SliceStable(mine, func(i, j int) bool { return rank[dashKey(mine[i])] < rank[dashKey(mine[j])] })

	// Вся доска: открытые задачи неархивных проектов по тем же видам.
	boardN := map[string]int{}
	vis, vargs := store.VisSQL(ctx, "t.project")
	if vis != "" {
		vis = " AND " + vis
	}
	// #nosec G202 -- константа FlowCatSQL и VisSQL (плейсхолдеры)
	crow, err := s.DB.QueryContext(ctx, `SELECT `+store.FlowCatSQL+`, COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id
		WHERE st.category IN ('backlog', 'active', 'waiting') AND NOT st.project_archived`+vis+` GROUP BY 1`, vargs...)
	if err != nil {
		return nil, err
	}
	for crow.Next() {
		var k string
		var n int
		if err := crow.Scan(&k, &n); err != nil {
			crow.Close()
			return nil, err
		}
		boardN[k] = n
	}
	crow.Close()
	if err := crow.Err(); err != nil {
		return nil, err
	}
	var nBlocked int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks t JOIN task_state st ON st.task_id = t.id
		WHERE st.category IN ('backlog', 'active', 'waiting') AND NOT st.project_archived AND `+store.OpenBlockerSQL+vis, vargs...).Scan(&nBlocked); err != nil {
		return nil, err
	}
	boardN["blocked"] = nBlocked
	d.BoardCounts = dashCounts(boardN)
	if len(mine) > dashLimit {
		mine = mine[:dashLimit]
	}
	d.Mine = mine

	// Ждут меня: владельца — статус с флагом «ждёт владельца» в процессе
	// проекта; любого — открытые задачи, которые держит моя открытая задача.
	blocked, err := s.List(ctx, store.Filter{Category: open, HasOpenBlockers: true, Sort: "priority"})
	if err != nil {
		return nil, err
	}
	seen := map[int64]bool{}
	if who == store.Owner {
		waiting, err := s.List(ctx, store.Filter{Category: []string{"waiting"}, Sort: "priority"})
		if err != nil {
			return nil, err
		}
		flagged := map[int64]bool{}
		rows, err := s.DB.QueryContext(ctx, `SELECT t.id FROM tasks t JOIN task_state st ON st.task_id = t.id
			JOIN workflow_statuses ws ON ws.workflow_id = st.workflow_id AND ws.key = t.status WHERE ws.waits_owner`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			flagged[id] = true
		}
		rows.Close()
		for _, t := range waiting {
			if flagged[t.ID] {
				d.WaitingOnMe = append(d.WaitingOnMe, WaitingTask{Task: t, Reason: t.StatusLabel})
				seen[t.ID] = true
			}
		}
	}
	held := map[int64][]int64{} // блокер → кого держит
	for _, t := range blocked {
		var mineBlocks []string
		for _, b := range t.OpenBlockers {
			held[b] = append(held[b], t.ID)
			if h, ok := myOpen[b]; ok {
				mineBlocks = append(mineBlocks, h)
			}
		}
		if _, me := myOpen[t.ID]; len(mineBlocks) > 0 && !seen[t.ID] && !me {
			d.WaitingOnMe = append(d.WaitingOnMe, WaitingTask{Task: t, Reason: "waits for " + strings.Join(mineBlocks, ", "), Blocks: mineBlocks})
			seen[t.ID] = true
		}
	}
	d.WaitingTotal = len(d.WaitingOnMe)
	if len(d.WaitingOnMe) > dashLimit {
		d.WaitingOnMe = d.WaitingOnMe[:dashLimit]
	}

	// Блокеры: кто держит больше всех — выше.
	ids := make([]int64, 0, len(held))
	for b := range held {
		ids = append(ids, b)
	}
	sort.Slice(ids, func(i, j int) bool {
		if len(held[ids[i]]) != len(held[ids[j]]) {
			return len(held[ids[i]]) > len(held[ids[j]])
		}
		return ids[i] < ids[j]
	})
	if len(ids) > 0 {
		got, err := s.List(ctx, store.Filter{IDs: ids})
		if err != nil {
			return nil, err
		}
		byID := map[int64]*store.Task{}
		for _, t := range got {
			byID[t.ID] = t
		}
		for _, b := range ids {
			t := byID[b]
			if t == nil || t.ProjectArchived {
				continue
			}
			if d.BlockersTotal++; len(d.Blockers) < dashLimit {
				d.Blockers = append(d.Blockers, BlockerTask{Task: t, Blocked: held[b]})
			}
		}
	}

	// Идущий спринт (он один на доску) и ближайший невыпущенный релиз по каждому проекту.
	if sp, err := svc.Sprints().Active(ctx); err != nil {
		return nil, err
	} else if sp != nil {
		d.Sprints = append(d.Sprints, sp)
	}
	projects, err := svc.Projects().List(ctx, false)
	if err != nil {
		return nil, err
	}
	for _, p := range projects {
		d.Names[p.Key] = p.Name
		vs, err := svc.Versions().List(ctx, p.Key, false)
		if err != nil {
			return nil, err
		}
		var next *service.VersionDTO
		for _, v := range vs {
			if v.Status != "unreleased" {
				continue
			}
			// С датой — ближайшая; без дат — первая по порядку выпуска.
			if next == nil || (v.ReleaseDate != "" && (next.ReleaseDate == "" || v.ReleaseDate < next.ReleaseDate)) {
				next = v
			}
		}
		if next != nil {
			d.Releases = append(d.Releases, next)
		}
	}
	sort.SliceStable(d.Releases, func(i, j int) bool {
		a, b := d.Releases[i].ReleaseDate, d.Releases[j].ReleaseDate
		return a != "" && (b == "" || a < b)
	})
	return d, nil
}
