package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"net"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/menkar-dev/doska/internal/runner/sys"
)

// Итоги запуска и состояние, по которому агента пора остановить (docs/agent-launch.md).
const (
	stateQueued   = "queued"
	stateStopping = "stopping"
	outDone       = "done"
	outFailed     = "failed"
	outStopped    = "stopped"
)

const (
	pollEvery    = 30 * time.Second // список читается и без сигнала: поток мог застрять в прокси
	refusedPause = 2 * time.Minute  // токен отозван: частый повтор только упёрся бы в ограничитель доски
	watchEvery   = 5 * time.Second
	refusedWait  = 20 * time.Second
	mistakePause = 10 * time.Minute // ошибку в запросе повтор не исправит
	checkTimeout = 30 * time.Second
	checkFresh   = 25 * time.Second
	stopGrace    = 10 * time.Second
	keepLogs     = 30 * 24 * time.Hour
)

var issueKey = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,31}-[0-9]{1,12}$`)

// engine — работающая программа.
type engine struct {
	home    Home
	log     *log.Logger
	board   atomic.Pointer[board]
	beat    atomic.Int64 // как часто отмечаться, наносекунды
	poll    time.Duration
	grace   time.Duration
	beatMin time.Duration
	minute  time.Duration // в тестах минута короче

	kick     chan struct{} // пора прочитать список
	again    chan struct{} // пора переподключить поток
	wg       sync.WaitGroup
	outdated atomic.Bool // доска говорит на более новой версии договора

	mu        sync.Mutex
	jobs      map[int64]*job
	deferred  map[int64]string // причина, уже отправленная доске: повтор разбудил бы нас же
	checks    map[int64]checked
	strange   map[int64]bool
	notBefore map[int64]time.Time // взятие отклонено: доска при отказе сама шлёт сигнал, и мы ходили бы по кругу
	setErr    string
	state     Status
	cut       context.CancelFunc // обрывает текущий поток
}

// job — запуск в памяти. active — занимает место: агент есть или вот-вот будет.
type job struct {
	rec     *record
	active  bool
	running atomic.Bool
	beatNow chan struct{}
	hurried bool // под engine.mu
}

type checked struct {
	at     time.Time
	reason string
}

func newEngine(h Home, c Credential, l *log.Logger) *engine {
	e := &engine{home: h, log: l, poll: pollEvery, grace: stopGrace, beatMin: 5 * time.Second, minute: time.Minute, kick: make(chan struct{}, 1), again: make(chan struct{}, 1),
		jobs: map[int64]*job{}, deferred: map[int64]string{}, checks: map[int64]checked{}, strange: map[int64]bool{}, notBefore: map[int64]time.Time{}}
	e.beat.Store(int64(30 * time.Second))
	e.board.Store(newBoard(c))
	e.state = Status{PID: os.Getpid(), Started: time.Now(), Board: c.Board}
	return e
}

// beatOf не даёт доске ни частить отметками, ни отменить их.
func beatOf(sec int) time.Duration { return time.Duration(min(max(sec, 1), 300)) * time.Second }

func poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// Run работает, пока не отменят ctx или не попросят закончить командой stop; перед выходом заканчивает своих агентов.
func (e *engine) Run(ctx context.Context) error {
	ctx, quit := context.WithCancel(ctx)
	defer quit()
	os.Remove(e.home.stopFile())
	e.showStatus(func(*Status) {})
	if err := e.recover(ctx); err != nil {
		return err
	}
	e.wg.Go(func() { e.listen(ctx) })
	e.wg.Go(func() { e.watch(ctx, quit) })
	var p pause
	t := time.NewTimer(0)
	defer t.Stop()
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			continue
		case <-e.kick:
		case <-t.C:
		}
		next := e.poll
		if err := e.schedule(ctx); err != nil && ctx.Err() == nil {
			e.offline(err)
			next = p.after(err)
			if useless(err) {
				next = refusedPause
			}
		} else {
			p.reset()
		}
		t.Reset(next)
	}
	e.wg.Wait()
	e.showStatus(func(s *Status) { s.PID, s.Connected = 0, false })
	return nil
}

func (e *engine) offline(err error) {
	e.showStatus(func(s *Status) {
		if s.Error != err.Error() {
			e.log.Printf("board: %v", err)
		}
		s.Error = err.Error()
	})
}

// listen держит поток сигналов.
func (e *engine) listen(ctx context.Context) {
	var p pause
	for ctx.Err() == nil {
		sctx, cut := context.WithCancel(ctx)
		e.mu.Lock()
		e.cut = cut
		e.mu.Unlock()
		err := e.board.Load().stream(sctx, func(event, data string) {
			switch event {
			case "hello":
				e.agree(data)
				p.reset()
				e.log.Print("connected to the board")
				e.showStatus(func(s *Status) { s.Connected, s.Error, s.Since = true, "", time.Now() })
			case "wake":
				poke(e.kick)
			}
		})
		cut()
		if ctx.Err() != nil {
			return
		}
		e.showStatus(func(s *Status) {
			if s.Connected {
				s.Since = time.Now()
			}
			s.Connected = false
		})
		e.offline(err)
		wait := p.after(err)
		if useless(err) {
			wait = refusedPause
		}
		select {
		case <-ctx.Done():
		case <-e.again:
			p.reset()
		case <-time.After(wait):
		}
	}
}

// agree сверяет версию договора из hello.
func (e *engine) agree(data string) {
	var hello struct{ Protocol int }
	json.Unmarshal([]byte(data), &hello)
	old := hello.Protocol > protocol
	if e.outdated.Swap(old) != old && old {
		e.log.Print("the board needs a newer doska-runner: update it; no new launches are taken until then")
	}
}

// watch замечает сон, смену сети и новый вход: старые соединения после них ждать нельзя.
func (e *engine) watch(ctx context.Context, quit func()) {
	t := time.NewTicker(watchEvery)
	defer t.Stop()
	last, addrs, signed := time.Now().Round(0), addresses(), e.signedAt()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if _, err := os.Stat(e.home.stopFile()); err == nil {
			e.log.Print("asked to stop")
			quit()
			return
		}
		now, a, s, why := time.Now().Round(0), addresses(), e.signedAt(), ""
		if now.Sub(last) > 3*watchEvery {
			why = "the computer woke up"
		} else if a != addrs {
			why = "the network changed"
		}
		if s != signed {
			if c, _, err := e.home.credential(); err != nil {
				e.log.Printf("login: %v", err)
			} else {
				e.board.Store(newBoard(c))
				e.showStatus(func(st *Status) { st.Board = c.Board })
				why = "new sign-in"
			}
		}
		last, addrs, signed = now, a, s
		if why != "" {
			e.log.Printf("%s: reconnecting", why)
			e.reconnect()
		}
	}
}

func (e *engine) reconnect() {
	e.board.Load().hc.CloseIdleConnections()
	poke(e.again)
	e.mu.Lock()
	cut := e.cut
	for _, j := range e.jobs { // запуск за это время могли отдать другому
		poke(j.beatNow)
	}
	e.mu.Unlock()
	if cut != nil {
		cut()
	}
	poke(e.kick)
}

func (e *engine) signedAt() time.Time {
	fi, err := os.Stat(e.home.path("login.json"))
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

func addresses() string {
	as, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	var out []string
	for _, a := range as {
		n, ok := a.(*net.IPNet)
		// Временные адреса IPv6 меняются сами по себе.
		if ok && n.IP.To4() != nil && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			out = append(out, n.String())
		}
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

// recover разбирает записи прежней программы: лишние процессы заканчивает, о несообщённом сообщает, начатое взятие
// доводит до ответа тем же ключом.
func (e *engine) recover(ctx context.Context) error {
	recs, err := e.home.records()
	if err != nil {
		return err
	}
	mine := fingerprint(e.board.Load().token)
	for _, r := range recs {
		if r.Phase != phaseEnded && sys.KillLeft(r.Proc, r.Mark) {
			e.log.Printf("%s: an agent of the previous program is ended", r.Issue)
		}
		if r.Owner != mine {
			e.log.Printf("%s: launch %d belongs to another token, forgotten", r.Issue, r.ID)
			e.forget(r.ID)
			continue
		}
		j := &job{rec: r, beatNow: make(chan struct{}, 1), active: r.Phase == phaseClaiming}
		e.mu.Lock()
		e.jobs[r.ID] = j
		e.mu.Unlock()
		if r.Phase == phaseHeld {
			e.end(j, outFailed, "the launch program on the computer was restarted")
		}
		if j.rec.Phase == phaseEnded {
			e.wg.Go(func() { e.report(ctx, j) })
		} else {
			e.wg.Go(func() { e.take(ctx, j) })
		}
	}
	return nil
}

// schedule читает список запусков и берёт то, что можно.
func (e *engine) schedule(ctx context.Context) error {
	b := e.board.Load()
	l, err := b.runs(ctx)
	if err != nil {
		return err
	}
	e.showStatus(func(s *Status) {
		s.Error = ""
		if !s.Connected { // доска отвечает: досиживать паузу потоку незачем
			poke(e.again)
		}
	})
	if l.Heartbeat > 0 {
		e.beat.Store(int64(max(beatOf(l.Heartbeat), e.beatMin)))
	}
	set, setErr := e.home.loadSettings()
	e.settingsError(setErr)
	e.hurry(l.Runs)
	seen := map[int64]bool{}
	for _, r := range l.Runs {
		seen[r.ID] = true
		e.mu.Lock()
		_, ours := e.jobs[r.ID]
		early := time.Now().Before(e.notBefore[r.ID])
		odd := r.Mine && !ours && !early && !e.strange[r.ID]
		if odd {
			e.strange[r.ID] = true
		}
		e.mu.Unlock()
		if odd {
			e.log.Printf("%s: launch %d is held under this token by another program or its record is gone", r.Issue, r.ID)
		}
		if ours || early || r.Mine || r.State != stateQueued {
			continue
		}
		reason := "the settings on the computer have an error"
		if e.outdated.Load() {
			reason = "doska-runner on the computer has to be updated"
		} else if setErr == nil {
			reason = e.obstacle(ctx, set, r)
		}
		if reason != "" {
			e.postpone(ctx, r, reason)
			continue
		}
		rec := &record{ID: r.ID, Owner: fingerprint(b.token), Issue: r.Issue, Project: r.Project, Agent: plain(r.Agent), Role: r.Role,
			Claim: randomKey(), Mark: randomKey(), Phase: phaseClaiming}
		if err := e.home.save(rec); err != nil {
			e.log.Printf("%s: %v", r.Issue, err)
			e.postpone(ctx, r, "the computer cannot save its state")
			continue
		}
		j := &job{rec: rec, active: true, beatNow: make(chan struct{}, 1)}
		e.mu.Lock()
		e.jobs[r.ID] = j
		delete(e.deferred, r.ID)
		e.mu.Unlock()
		e.wg.Go(func() { e.take(ctx, j) })
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	drop := func(id int64) bool { return !seen[id] }
	maps.DeleteFunc(e.deferred, func(id int64, _ string) bool { return drop(id) })
	maps.DeleteFunc(e.checks, func(id int64, _ checked) bool { return drop(id) })
	maps.DeleteFunc(e.strange, func(id int64, _ bool) bool { return drop(id) })
	maps.DeleteFunc(e.notBefore, func(id int64, _ time.Time) bool { return drop(id) })
	return nil
}

// hurry — человек нажал «Остановить» или запуск у нас забрали: отметка, из ответа на которую агент это узнаёт, идёт
// сразу, а не через свои полминуты.
func (e *engine) hurry(runs []run) {
	state := map[int64]string{}
	for _, r := range runs {
		if r.Mine {
			state[r.ID] = r.State
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for id, j := range e.jobs {
		s := state[id]
		if j.running.Load() && (s == "" || s == stateStopping) && !j.hurried {
			j.hurried = true
			poke(j.beatNow)
		} else if s != "" && s != stateStopping {
			j.hurried = false
		}
	}
}

func (e *engine) settingsError(err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if msg != "" && msg != e.setErr {
		e.log.Print(msg)
	}
	e.setErr = msg
}

// obstacle — почему запуск пока нельзя взять; пусто — можно.
func (e *engine) obstacle(ctx context.Context, set *Settings, r run) string {
	if r.ID <= 0 {
		return "unexpected launch number"
	}
	if !issueKey.MatchString(r.Issue) {
		return "unexpected issue key"
	}
	p, ok := set.Projects[r.Project]
	if !ok {
		return "the project is not set up on this computer"
	}
	role, ok := set.role(p, r.Role)
	if !ok {
		return "there is no command for this role on this computer"
	}
	if _, err := program(role.Command[0]); err != nil {
		e.log.Printf("%s: %v", r.Issue, err)
		return "the agent program is not found on this computer"
	}
	n := 0
	e.mu.Lock()
	for _, j := range e.jobs {
		if j.active {
			n++
		}
	}
	e.mu.Unlock()
	if n >= set.MaxAgents {
		return fmt.Sprintf("the computer is at its limit of agents: %d", set.MaxAgents)
	}
	if len(set.Check) == 0 {
		return ""
	}
	e.mu.Lock()
	c, ok := e.checks[r.ID]
	e.mu.Unlock()
	if !ok || time.Since(c.at) > checkFresh {
		c = checked{at: time.Now(), reason: e.check(ctx, set, r)}
		e.mu.Lock()
		e.checks[r.ID] = c
		e.mu.Unlock()
	}
	return c.reason
}

// check — проверка человека перед запуском: код 0 — можно, иначе первая строка её вывода становится причиной.
func (e *engine) check(ctx context.Context, set *Settings, r run) string {
	name, err := program(set.Check[0])
	if err != nil {
		e.log.Print(err)
		return "the check before a launch is not found on this computer"
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	c := exec.CommandContext(ctx, name, fill(set.Check[1:], r.Issue)...)
	sys.Whole(c)
	c.WaitDelay = time.Second
	c.Env = append(e.environ(), "DOSKA_ISSUE="+r.Issue, "DOSKA_PROJECT="+r.Project, "DOSKA_ROLE="+plain(r.Role))
	var out head
	c.Stdout = &out
	err = c.Run()
	if err == nil {
		return ""
	}
	if ctx.Err() != nil {
		return "the check before a launch did not finish in time"
	}
	for _, l := range strings.Split(string(out), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return "the check before a launch says no"
}

// head держит только начало вывода: из него нужна одна строка.
type head []byte

func (h *head) Write(b []byte) (int, error) {
	*h = append(*h, b[:min(len(b), 4096-len(*h))]...)
	return len(b), nil
}

func (e *engine) postpone(ctx context.Context, r run, reason string) {
	e.mu.Lock()
	same := e.deferred[r.ID] == reason
	e.mu.Unlock()
	if same {
		return
	}
	if err := e.board.Load().postpone(ctx, r.ID, reason); err != nil {
		e.log.Printf("%s: %v", r.Issue, err)
		if !useless(err) {
			return
		}
	}
	e.log.Printf("%s: waits: %s", r.Issue, reason)
	e.mu.Lock()
	e.deferred[r.ID] = reason
	e.mu.Unlock()
}

// environ — окружение для команд человека: без своей папки и без переменных, где оказался токен.
func (e *engine) environ() []string {
	token := e.board.Load().token
	return slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, v, _ := strings.Cut(kv, "=")
		return strings.EqualFold(k, HomeEnv) || token != "" && strings.Contains(v, token)
	})
}

func (e *engine) forget(id int64) {
	if err := e.home.drop(id); err != nil {
		e.log.Print(err)
	}
	e.mu.Lock()
	delete(e.jobs, id)
	e.notBefore[id] = time.Now().Add(refusedWait) // список, прочитанный до итога, ещё называет запуск нашим
	e.mu.Unlock()
	e.showStatus(func(*Status) {})
	poke(e.kick) // место освободилось
}
