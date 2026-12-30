package service

import (
	"cmp"
	"context"
	"log"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

var usageAudiences = [2]issue.UsageAudience{issue.UsagePeople, issue.UsageAgents}

type usageKey struct {
	day, name string
	audience  issue.UsageAudience
}

// UsageService counts in memory and adds the numbers to the database from a background loop.
type UsageService struct {
	repo issue.UsageRepo
	acl  Access
	now  func() time.Time

	turn    sync.Mutex // the switch in the database and in memory change together
	enabled atomic.Bool
	names   map[string]int // read only after NewUsageService
	counts  [][2]atomic.Int64

	mu      sync.Mutex // guards pending and one writer at a time
	pending map[usageKey]int64
}

func NewUsageService(repo issue.UsageRepo, acl Access, now func() time.Time) *UsageService {
	s := &UsageService{repo: repo, acl: acl, now: now, names: map[string]int{}, pending: map[usageKey]int64{}}
	for _, list := range [][]string{issue.UsageScreens, issue.UsageBrowser, issue.UsageServer, issue.UsageAgentNames} {
		for _, n := range list {
			if _, ok := s.names[n]; !ok {
				s.names[n] = len(s.names)
			}
		}
	}
	s.counts = make([][2]atomic.Int64, len(s.names))
	return s
}

func (s *UsageService) Enabled() bool { return s.enabled.Load() }

// Count refuses a name that is not in the list, whether the statistics are on or not.
func (s *UsageService) Count(name string, audience issue.UsageAudience, n int) error {
	i, ok := s.names[name]
	a := slices.Index(usageAudiences[:], audience)
	if !ok || a < 0 {
		return i18n.Invalid("err.usage.unknown_name")
	}
	if s.enabled.Load() {
		s.counts[i][a].Add(int64(n))
	}
	return nil
}

// CountBrowser takes a batch from a signed-in browser: all of it or nothing.
func (s *UsageService) CountBrowser(counts map[string]int) error {
	if len(counts) > issue.UsageBatchNames {
		return i18n.Invalid("err.usage.batch")
	}
	for name, n := range counts {
		if !slices.Contains(issue.UsageBrowser, name) {
			return i18n.Invalid("err.usage.unknown_name")
		}
		if n < 1 || n > issue.UsageBatchAmount {
			return i18n.Invalid("err.usage.batch")
		}
	}
	for name, n := range counts {
		if err := s.Count(name, issue.UsagePeople, n); err != nil {
			return err
		}
	}
	return nil
}

// Load reads the switch; another process may have turned it.
func (s *UsageService) Load(ctx context.Context) error {
	s.turn.Lock()
	defer s.turn.Unlock()
	on, err := s.repo.UsageEnabled(ctx)
	if err == nil {
		s.enabled.Store(on)
	}
	return err
}

func (s *UsageService) SetEnabled(ctx context.Context, on bool) error {
	if err := s.requireAdmin(ctx); err != nil {
		return err
	}
	s.turn.Lock()
	defer s.turn.Unlock()
	if err := s.repo.SetUsageEnabled(ctx, on, issue.AuditWho(ctx)); err != nil {
		return err
	}
	s.enabled.Store(on)
	if !on {
		s.drop()
	}
	return nil
}

// drain moves the counters to pending under today: the last minute before midnight goes to the new day. mu is held.
func (s *UsageService) drain() {
	day := s.now().Format(store.DateLayout)
	for name, i := range s.names {
		for a, audience := range usageAudiences {
			if n := s.counts[i][a].Swap(0); n != 0 {
				s.pending[usageKey{day, name, audience}] += n
			}
		}
	}
}

func (s *UsageService) drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drain()
	clear(s.pending)
}

// Flush adds what was counted to the rows of the day. On failure the numbers stay for the next round.
func (s *UsageService) Flush(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drain()
	if !s.enabled.Load() {
		clear(s.pending)
		return nil
	}
	// one order for every process, so that two upserts cannot deadlock
	keys := slices.SortedFunc(maps.Keys(s.pending), func(a, b usageKey) int {
		return cmp.Or(cmp.Compare(a.day, b.day), cmp.Compare(a.name, b.name), cmp.Compare(a.audience, b.audience))
	})
	rows := make([]issue.UsageRow, 0, len(keys))
	for _, k := range keys {
		rows = append(rows, issue.UsageRow{Day: k.day, Name: k.name, Audience: k.audience, N: s.pending[k]})
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := s.repo.AddUsage(ctx, rows); err != nil {
		return err
	}
	clear(s.pending)
	return nil
}

func (s *UsageService) dayAgo(days int) string {
	return s.now().AddDate(0, 0, -days).Format(store.DateLayout)
}

// Tick is one round of the background loop.
func (s *UsageService) Tick(ctx context.Context) {
	if err := s.Load(ctx); err != nil {
		log.Printf("usage statistics: %v", err)
	}
	if err := s.Flush(ctx); err != nil {
		log.Printf("usage statistics: %v", err)
	}
	if err := s.repo.DeleteUsageBefore(ctx, s.dayAgo(issue.UsageRetentionDays)); err != nil {
		log.Printf("usage statistics: %v", err)
	}
}

// Loop does not write on the way out: requests still run then, the caller flushes after them.
func (s *UsageService) Loop(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	s.Tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Tick(ctx)
		}
	}
}

func (s *UsageService) Report(ctx context.Context) (UsageReportDTO, error) {
	out := UsageReportDTO{RetentionDays: issue.UsageRetentionDays}
	if err := s.requireAdmin(ctx); err != nil {
		return out, err
	}
	if err := s.Load(ctx); err != nil {
		return out, err
	}
	out.Enabled = s.Enabled()
	if err := s.Flush(ctx); err != nil {
		log.Printf("usage statistics: %v", err)
	}
	totals, err := s.repo.UsageTotals(ctx, s.dayAgo(6), s.dayAgo(29))
	if err != nil {
		return out, err
	}
	type at struct {
		name     string
		audience issue.UsageAudience
	}
	by := map[at]issue.UsageTotal{}
	for _, t := range totals {
		by[at{t.Name, t.Audience}] = t
	}
	group := func(key string, audience issue.UsageAudience, names []string) UsageGroupDTO {
		g := UsageGroupDTO{Key: key}
		for _, n := range names {
			t := by[at{n, audience}]
			if t.Month == 0 {
				g.Unused = append(g.Unused, n)
				continue
			}
			g.Rows = append(g.Rows, UsageRowDTO{Name: n, Week: int(t.Week), Month: int(t.Month)})
			g.MaxWeek, g.MaxMonth = max(g.MaxWeek, int(t.Week)), max(g.MaxMonth, int(t.Month))
		}
		slices.SortStableFunc(g.Rows, func(a, b UsageRowDTO) int {
			return cmp.Or(cmp.Compare(b.Month, a.Month), cmp.Compare(b.Week, a.Week))
		})
		return g
	}
	out.Groups = []UsageGroupDTO{
		group("screens", issue.UsagePeople, issue.UsageScreens),
		group("controls", issue.UsagePeople, slices.Concat(issue.UsageBrowser, issue.UsageServer)),
		group("agents", issue.UsageAgents, issue.UsageAgentNames),
	}
	return out, nil
}

// DeleteAll removes every counter, the ones not written yet included.
func (s *UsageService) DeleteAll(ctx context.Context) error {
	if err := s.requireAdmin(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drain()
	clear(s.pending)
	return s.repo.DeleteUsage(ctx, issue.AuditWho(ctx))
}

func (s *UsageService) requireAdmin(ctx context.Context) error {
	return issue.RequireAdmin(s.acl.IsAdmin(ctx))
}
