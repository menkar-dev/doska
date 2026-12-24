package issue

import (
	"context"
	"crypto/subtle"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Запуск агента из карточки. Доска процессов не поднимает: ведёт таблицу запусков, а берёт их программа на
// компьютере человека (docs/agent-launch.md).

// Состояния запуска. Идущие — первые четыре: у карточки такой не больше одного.
const (
	RunQueued   = "queued"
	RunClaimed  = "claimed"
	RunRunning  = "running"
	RunStopping = "stopping"
	RunDone     = "done"
	RunFailed   = "failed"
	RunStopped  = "stopped"
	RunLost     = "lost"
)

const (
	// RunLease — сколько программа может молчать; RunHeartbeat — как часто ей отмечаться.
	RunLease     = 90 * time.Second
	RunHeartbeat = 30 * time.Second
	// RunQueueTTL — сколько запуск ждёт программу: старое нажатие не поднимает процесс через несколько дней.
	RunQueueTTL = 24 * time.Hour
	MaxRunLimit = 20

	maxRunNote   = 200
	minClaim     = 16
	maxClaim     = 128
	maxRunsShown = 5
)

// Причины, которые ставит сама доска, — ключи каталога; текст программы хранится как есть.
const (
	RunNotePrefix     = "@"
	RunNoteReassigned = "@reassigned"
	RunNoteExpired    = "@expired"
	RunNoteMoved      = "@moved"
	RunNoteOff        = "@off"
	RunNoteClosed     = "@closed"
	RunNoteBusy       = "@busy"
	RunNoteGone       = "@gone"
	RunNoteLate       = "@late"
	RunNoteRestored   = "@restored"
)

// Run — запуск. Agent — имя, которым агент подпишется; пусто — любое свободное имя роли Role, его назовёт взятие.
type Run struct {
	ID        int64
	Task      int64
	Project   string
	Agent     string
	Role      string
	State     string
	Note      string
	StartedBy string
	StoppedBy string
	Runner    int64
	ClaimHash string
	CreatedAt string
	ClaimedAt string
	RunningAt string
	EndedAt   string
	Lease     string // до какого времени ждём отметку
}

func (r *Run) Active() bool {
	return r.State == RunQueued || r.Held()
}

// Held — запуск у программы.
func (r *Run) Held() bool {
	return r.State == RunClaimed || r.State == RunRunning || r.State == RunStopping
}

// RunIssue — карточка глазами запуска.
type RunIssue struct {
	Key      string
	Project  string
	Closed   bool
	Archived bool
	Blocked  bool
}

// LaunchSettings — запуск в проекте; без строки в базе он выключен.
type LaunchSettings struct {
	Project string
	Enabled bool
	Limit   int
}

// Person — человек, вошедший в браузере и вправе запускать агентов. Собирает его только PersonOf по живому входу,
// поэтому у запроса с токеном, MCP и внутреннего вызова его быть не может.
type Person struct {
	name  string
	owner bool
}

func (p Person) Owner() bool { return p.owner }

func (p Person) Name() string { return p.name }

func (p Person) check() error {
	if p.name == "" {
		return i18n.Forbidden("err.runs.person")
	}
	return nil
}

// PersonOf — человек живого входа session: владелец или администратор, которому владелец это разрешил. Пока у владельца
// нет пароля, его вход открывает общий токен, а этим входом можно завести любого администратора, поэтому до пароля не
// запускает никто, а после — только те, кого владелец назвал сам.
func PersonOf(ctx context.Context, sessions SessionRepo, users UserRepo, runs RunRepo, session string, now time.Time) (Person, error) {
	if session == "" {
		return Person{}, i18n.Forbidden("err.runs.person")
	}
	s, found, err := sessions.LiveSession(ctx, session, now)
	if err != nil {
		return Person{}, err
	}
	var u *User
	if found {
		if u, found, err = users.UserByID(ctx, s.UserID); err != nil {
			return Person{}, err
		}
	}
	switch {
	case !found || u.Disabled || u.Kind == KindAgent:
		return Person{}, i18n.Forbidden("err.runs.person")
	case !GlobalAdmin(u.Role, u.Kind):
		return Person{}, i18n.Forbidden("err.forbidden.admins_only")
	}
	owner, err := LoadOwner(ctx, users)
	if err != nil {
		return Person{}, err
	}
	if !owner.HasPassword {
		return Person{}, i18n.Forbidden("err.runs.owner_password")
	}
	if u.Kind != KindOwner {
		if ok, err := runs.Launcher(ctx, u.ID); err != nil {
			return Person{}, err
		} else if !ok {
			return Person{}, i18n.Forbidden("err.runs.not_allowed")
		}
	}
	return Person{name: u.Author, owner: u.Kind == KindOwner}, nil
}

// SetLauncher разрешает администратору запускать агентов или снимает разрешение; решает только владелец.
func SetLauncher(ctx context.Context, units UserUnits, p Person, now time.Time, id int64, on bool) error {
	if err := p.check(); err != nil {
		return err
	}
	if !p.owner {
		return i18n.Forbidden("err.runs.owner_only")
	}
	return units.Write(ctx, func(u UserUnit) error {
		x, found, err := u.UserTx().UserByID(ctx, id)
		if err != nil {
			return err
		}
		if !found || x.Kind != KindHuman {
			return i18n.NotFound("err.nf.user_id", id)
		}
		if on && (x.Disabled || !GlobalAdmin(x.Role, x.Kind)) {
			return i18n.Invalid("err.runs.launcher")
		}
		return setLauncher(ctx, u, p.name, x, on, stampOf(now))
	})
}

func setLauncher(ctx context.Context, u UserUnit, by string, x *User, on bool, at string) error {
	changed, err := u.RunTx().SetLauncher(ctx, x.ID, on, by, at)
	if err != nil || !changed {
		return err
	}
	key := "au.launcher_off"
	if on {
		key = "au.launcher_on"
	}
	return u.Audit(ctx, by, "user:"+x.Username, Ev(key, x.Username))
}

// dropLauncher — вход в учётку x сменил не её хозяин и не владелец: войти под ней теперь может и другой.
func dropLauncher(ctx context.Context, u UserUnit, x *User) error {
	if p := PrincipalOf(ctx); x.Kind != KindHuman || p != nil && (p.Owner || p.Name == x.Author) {
		return nil
	}
	return setLauncher(ctx, u, AuditWho(ctx), x, false, "")
}

func stampOf(t time.Time) string { return t.UTC().Format(TimeLayout) }

func runSubject(key string) string { return "issue:" + key }

// LaunchInput — кого запустить: имя агента или роль пула.
type LaunchInput struct {
	Agent string
	Role  string
}

// Launch ставит запуск в очередь.
func Launch(ctx context.Context, units UserUnits, p Person, now time.Time, task int64, in LaunchInput) (*Run, error) {
	return launch(ctx, units, p, now, task, in, "au.run_launched")
}

// RetryRun — новый запуск вместо закончившегося: тот же агент, запустил нажавший.
func RetryRun(ctx context.Context, units UserUnits, p Person, now time.Time, old *Run) (*Run, error) {
	return launch(ctx, units, p, now, old.Task, LaunchInput{Agent: old.Agent, Role: old.Role}, "au.run_retried")
}

func launch(ctx context.Context, units UserUnits, p Person, now time.Time, task int64, in LaunchInput, audit string) (*Run, error) {
	if err := p.check(); err != nil {
		return nil, err
	}
	var out *Run
	err := units.Write(ctx, func(u UserUnit) error {
		rt := u.RunTx()
		i, err := launchable(ctx, rt, task)
		if err != nil {
			return err
		}
		if _, found, err := rt.ActiveRun(ctx, task); err != nil {
			return err
		} else if found {
			return i18n.Conflict("err.runs.active")
		}
		r := &Run{Task: task, Project: i.Project, State: RunQueued, StartedBy: p.name, CreatedAt: stampOf(now)}
		if r.Agent, r.Role, err = runTarget(ctx, u.AgentTx(), in); err != nil {
			return err
		}
		if r.ID, err = rt.InsertRun(ctx, *r); err != nil {
			return err
		}
		out = r
		if r.Agent != "" {
			if err := assignRun(ctx, u, r, r.Agent); err != nil {
				return err
			}
		}
		return u.Audit(ctx, p.name, runSubject(i.Key), Ev(audit, i.Key, orStr(r.Agent, r.Role)))
	})
	return out, err
}

// assignRun назначает карточку агенту запуска обычной правкой: с записью в историю и уведомлениями. Второго запуска она
// не даёт: назначение запускает только через Assigned.
func assignRun(ctx context.Context, u UserUnit, r *Run, agent string) error {
	var warned []string
	return Apply(ctx, u.TaskScope(), r.Task, Patch{Author: r.StartedBy, Assignee: &agent}, &warned)
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func launchable(ctx context.Context, rt RunTx, task int64) (RunIssue, error) {
	i, found, err := rt.RunIssueOf(ctx, task)
	switch {
	case err != nil:
		return i, err
	case !found:
		return i, i18n.NotFound("err.nf.issue_id", task)
	case i.Closed || i.Archived:
		return i, i18n.Conflict("err.runs.closed")
	}
	s, err := rt.LaunchOf(ctx, i.Project)
	if err == nil && !s.Enabled {
		err = i18n.Conflict("err.runs.off")
	}
	return i, err
}

// runTarget — имя и роль запуска: псевдоним подписывается основным агентом.
func runTarget(ctx context.Context, at AgentTx, in LaunchInput) (name, role string, err error) {
	if in.Agent = strings.TrimSpace(in.Agent); in.Agent != "" {
		a, err := mainAgent(ctx, at, in.Agent)
		if err != nil {
			return "", "", err
		}
		if a == nil {
			return "", "", i18n.Invalid("err.runs.not_agent", in.Agent)
		}
		return a.Name, a.Role, nil
	}
	role = strings.ToLower(strings.TrimSpace(in.Role))
	pool, err := at.Pool(ctx, role)
	if err == nil && (role == "" || len(pool) == 0) {
		err = i18n.Invalid("err.runs.no_agent")
	}
	return "", role, err
}

// mainAgent — действующий агент под этим именем; nil — такого нет или он отключён.
func mainAgent(ctx context.Context, at AgentRepo, name string) (*Agent, error) {
	a, found, err := at.AgentByName(ctx, name)
	if err == nil && found && a.AliasOf != 0 {
		a, found, err = at.AgentByID(ctx, a.AliasOf)
	}
	if err != nil || !found || a.Disabled {
		return nil, err
	}
	return a, nil
}

// Assigned — человек сменил исполнителя карточки: ждущий запуск прежнего отменяется, новому агенту ставится свой.
// Начатый запуск не трогается. nil — запускать нечего.
func Assigned(ctx context.Context, units UserUnits, p Person, now time.Time, task int64, assignee string) (*Run, error) {
	if err := p.check(); err != nil {
		return nil, err
	}
	var out *Run
	err := units.Write(ctx, func(u UserUnit) error {
		rt := u.RunTx()
		i, found, err := rt.RunIssueOf(ctx, task)
		if err != nil || !found {
			return err
		}
		s, err := rt.LaunchOf(ctx, i.Project)
		if err != nil || !s.Enabled {
			return err
		}
		a, err := mainAgent(ctx, u.AgentTx(), assignee)
		if err != nil {
			return err
		}
		cur, active, err := rt.ActiveRun(ctx, task)
		if err != nil {
			return err
		}
		if active {
			if cur.State != RunQueued || a != nil && cur.Agent == a.Name {
				return nil
			}
			if _, err := rt.EndRun(ctx, cur.ID, RunQueued, RunStopped, RunNoteReassigned, p.name, stampOf(now)); err != nil {
				return err
			}
			if err := u.Audit(ctx, p.name, runSubject(i.Key), Ev("au.run_stopped", i.Key, orStr(cur.Agent, cur.Role))); err != nil {
				return err
			}
		}
		if a == nil || i.Closed || i.Archived || i.Blocked {
			return nil
		}
		r := &Run{Task: task, Project: i.Project, Agent: a.Name, Role: a.Role, State: RunQueued, StartedBy: p.name, CreatedAt: stampOf(now)}
		if r.ID, err = rt.InsertRun(ctx, *r); err != nil {
			return err
		}
		out = r
		return u.Audit(ctx, p.name, runSubject(i.Key), Ev("au.run_launched", i.Key, a.Name))
	})
	return out, err
}

// StopRun — «Остановить»: ждущий и потерянный кончаются сразу, начатый ждёт подтверждения программы.
func StopRun(ctx context.Context, units UserUnits, p Person, now time.Time, id int64) error {
	if err := p.check(); err != nil {
		return err
	}
	return units.Write(ctx, func(u UserUnit) error {
		rt := u.RunTx()
		r, found, err := rt.RunByID(ctx, id)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.run", id)
		}
		ok := false
		switch r.State {
		case RunQueued, RunLost:
			ok, err = rt.EndRun(ctx, id, r.State, RunStopped, "", p.name, stampOf(now))
		case RunClaimed, RunRunning:
			ok, err = rt.MoveRun(ctx, id, r.State, RunStopping, p.name)
		case RunStopping:
			return nil
		}
		if err != nil {
			return err
		}
		if !ok {
			return i18n.Conflict("err.runs.ended")
		}
		i, _, err := rt.RunIssueOf(ctx, r.Task)
		if err != nil {
			return err
		}
		return u.Audit(ctx, p.name, runSubject(i.Key), Ev("au.run_stopped", i.Key, orStr(r.Agent, r.Role)))
	})
}

// SetLaunch включает и выключает запуск в проекте; выключение отменяет ждущие запуски.
func SetLaunch(ctx context.Context, units UserUnits, p Person, now time.Time, s LaunchSettings) error {
	if err := p.check(); err != nil {
		return err
	}
	if s.Limit < 1 || s.Limit > MaxRunLimit {
		return i18n.Invalid("err.runs.limit_range", MaxRunLimit)
	}
	return units.Write(ctx, func(u UserUnit) error {
		rt := u.RunTx()
		old, err := rt.LaunchOf(ctx, s.Project)
		if err != nil || old == s {
			return err
		}
		if err := rt.PutLaunch(ctx, s); err != nil {
			return err
		}
		if !s.Enabled {
			queued, err := rt.QueuedRuns(ctx)
			if err != nil {
				return err
			}
			for _, r := range queued {
				if r.Project != s.Project {
					continue
				}
				if _, err := rt.EndRun(ctx, r.ID, RunQueued, RunStopped, RunNoteOff, p.name, stampOf(now)); err != nil {
					return err
				}
			}
			return u.Audit(ctx, p.name, ProjectSubject(s.Project), Ev("au.launch_off"))
		}
		return u.Audit(ctx, p.name, ProjectSubject(s.Project), Ev("au.launch_on", s.Limit))
	})
}

// SweepRuns помечает потерянными замолчавшие запуски и снимает те, что ждали слишком долго, чья карточка закрыта или уехала
// в другой проект. lost == false — сроки не судить: доска только что поднялась. Возвращает, менялось ли что-то.
func SweepRuns(ctx context.Context, units UserUnits, r RunRepo, now time.Time, lost bool) (bool, error) {
	at := stampOf(now)
	ids, err := r.StaleRuns(ctx, at, stampOf(now.Add(-RunQueueTTL)))
	if err != nil || len(ids) == 0 {
		return false, err
	}
	changed := false
	err = units.Write(ctx, func(u UserUnit) error {
		rt := u.RunTx()
		for _, id := range ids {
			x, found, err := rt.RunByID(ctx, id)
			if err != nil {
				return err
			}
			if !found {
				continue
			}
			i, _, err := rt.RunIssueOf(ctx, x.Task)
			if err != nil {
				return err
			}
			ok := false
			switch {
			case x.State == RunQueued && i.Project != x.Project:
				ok, err = rt.EndRun(ctx, id, RunQueued, RunStopped, RunNoteMoved, "", at)
			case x.State == RunQueued && (i.Closed || i.Archived):
				ok, err = rt.EndRun(ctx, id, RunQueued, RunStopped, RunNoteClosed, "", at)
			case x.State == RunQueued && x.CreatedAt < stampOf(now.Add(-RunQueueTTL)):
				ok, err = rt.EndRun(ctx, id, RunQueued, RunStopped, RunNoteExpired, "", at)
			case x.Held() && lost && x.Lease < at:
				// Кто остановил, остаётся в строке: вернувшаяся программа увидит «Остановить».
				if ok, err = rt.EndRun(ctx, id, x.State, RunLost, x.Note, x.StoppedBy, at); err == nil && ok {
					err = returnName(ctx, u.AgentTx(), x.Agent, i.Key)
				}
			}
			if err != nil {
				return err
			}
			changed = changed || ok
		}
		return nil
	})
	return changed, err
}

// ClaimRun — программа берёт запуск вместе с именем агента. Ключ claim придумывает программа: повтор после потерянного
// ответа вернёт тот же запуск, а второй процесс с тем же токеном его не тронет.
func ClaimRun(ctx context.Context, units UserUnits, now time.Time, runner *Runner, id int64, claim string) (*Run, error) {
	if len(claim) < minClaim || len(claim) > maxClaim {
		return nil, i18n.Invalid("err.runs.claim", minClaim, maxClaim)
	}
	var out *Run
	var refused error // отказ, при котором запись всё же нужна: причина видна в карточке
	err := units.Write(ctx, func(u UserUnit) error {
		rt, at := u.RunTx(), u.AgentTx()
		r, err := runnerRun(ctx, rt, runner, id)
		if err != nil {
			return err
		}
		if r.Held() && r.Runner == runner.ID && sameClaim(r, claim) {
			out = r
			return nil
		}
		if r.State != RunQueued {
			return i18n.Conflict("err.runs.taken")
		}
		s, err := rt.LaunchOf(ctx, r.Project)
		if err != nil {
			return err
		}
		i, _, err := rt.RunIssueOf(ctx, r.Task)
		if err != nil {
			return err
		}
		if !s.Enabled || i.Project != r.Project || i.Closed || i.Archived {
			return i18n.Conflict("err.runs.off")
		}
		busy, err := rt.Working(ctx, r.Project)
		if err != nil {
			return err
		}
		if busy >= s.Limit {
			return i18n.Conflict("err.runs.limit")
		}
		until := stampOf(now.Add(RunLease))
		a, taken, err := takeName(ctx, at, r, i.Key, stampOf(now), until)
		if err != nil {
			return err
		}
		if a == nil {
			refused = i18n.Conflict("err.runs.agent_gone")
			_, err := rt.EndRun(ctx, id, RunQueued, RunFailed, RunNoteGone, "", stampOf(now))
			return err
		}
		if !taken {
			refused = i18n.Conflict("err.runs.agent_busy", orStr(r.Agent, r.Role))
			return rt.SetRunNote(ctx, id, RunNoteBusy)
		}
		ok, err := rt.TakeRun(ctx, id, runner.ID, hashSecret(claim), a.Name, a.Role, stampOf(now), until)
		if err != nil {
			return err
		}
		if !ok {
			return i18n.Conflict("err.runs.taken")
		}
		if r.Agent == "" { // запуск по роли: имя выбрало взятие
			if err := assignRun(ctx, u, r, a.Name); err != nil {
				return err
			}
		}
		out, _, err = rt.RunByID(ctx, id)
		return err
	})
	if err == nil {
		err = refused
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// runnerRun — запуск из проекта программы; чужой отвечает как несуществующий.
func runnerRun(ctx context.Context, rt RunTx, runner *Runner, id int64) (*Run, error) {
	r, found, err := rt.RunByID(ctx, id)
	if err == nil && (!found || r.Runner != runner.ID && !slices.Contains(runner.Projects, r.Project)) {
		err = i18n.NotFound("err.nf.run", id)
	}
	return r, err
}

func sameClaim(r *Run, claim string) bool {
	return r.ClaimHash != "" && subtle.ConstantTimeCompare([]byte(r.ClaimHash), []byte(hashSecret(claim))) == 1
}

// takeName — агент запуска и его имя под карточку; a == nil — такого агента больше нет, taken == false — имя занято
// другой карточкой. Имя, оставшееся за этой же карточкой, переходит к запуску: другого идущего у неё нет.
func takeName(ctx context.Context, at AgentTx, r *Run, card, now, until string) (a *Agent, taken bool, err error) {
	var order []*Agent
	if r.Agent != "" {
		a, err := mainAgent(ctx, at, r.Agent)
		if err != nil || a == nil {
			return nil, false, err
		}
		if a.Role == "" {
			return a, true, nil
		}
		order = []*Agent{a}
	} else if order, err = at.Pool(ctx, r.Role); err != nil || len(order) == 0 {
		return nil, false, err
	}
	for _, a := range order {
		if r.Agent != "" && strings.EqualFold(a.LeaseCard, card) {
			if err := at.DropLease(ctx, a.ID); err != nil {
				return nil, false, err
			}
		}
		ok, err := at.TakeLease(ctx, a.ID, now, until, card)
		if err != nil || ok {
			return a, ok, err
		}
	}
	return order[0], false, nil
}

// returnName освобождает имя, если оно всё ещё за этой карточкой.
func returnName(ctx context.Context, at AgentTx, name, card string) error {
	a, found, err := at.AgentByName(ctx, name)
	if err != nil || !found || !strings.EqualFold(a.LeaseCard, card) || a.LeasedUntil == "" {
		return err
	}
	return at.DropLease(ctx, a.ID)
}

// holdName продлевает имя запуска; не продлилось (истекло или освобождено) — берёт заново, если оно свободно.
// false — имя занято другой карточкой или такого агента больше нет.
func holdName(ctx context.Context, at AgentTx, name, card string, now time.Time) (bool, error) {
	a, found, err := at.AgentByName(ctx, name)
	if err != nil || !found {
		return false, err
	}
	if a.Role == "" {
		return true, nil
	}
	until := stampOf(now.Add(RunLease))
	if a.Busy(now) {
		if !strings.EqualFold(a.LeaseCard, card) {
			return false, nil
		}
		if a.LeasedUntil >= until {
			return true, nil
		}
		return true, at.ExtendLease(ctx, a.ID, stampOf(now), until)
	}
	return at.TakeLease(ctx, a.ID, stampOf(now), until, card)
}

// mayReturn — потерянный запуск вправе продолжить: карточку не запустили заново, в пределе проекта есть место, имя
// свободно или осталось за ним.
func mayReturn(ctx context.Context, u UserUnit, r *Run, card string, now time.Time) (bool, error) {
	rt := u.RunTx()
	if _, active, err := rt.ActiveRun(ctx, r.Task); err != nil || active {
		return false, err
	}
	s, err := rt.LaunchOf(ctx, r.Project)
	if err != nil {
		return false, err
	}
	if busy, err := rt.Working(ctx, r.Project); err != nil || busy >= s.Limit {
		return false, err
	}
	return holdName(ctx, u.AgentTx(), r.Agent, card, now)
}

// heldRun — запуск, ключ которого у этой программы.
func heldRun(ctx context.Context, rt RunTx, runner *Runner, id int64, claim string) (*Run, error) {
	r, err := runnerRun(ctx, rt, runner, id)
	if err == nil && (r.Runner != runner.ID || !sameClaim(r, claim)) {
		err = i18n.Conflict("err.runs.not_yours")
	}
	return r, err
}

// BeatRun — отметка «жив». Потерянный запуск возвращается, если его место никто не занял, иначе он остановлен и
// программа завершает агента.
func BeatRun(ctx context.Context, units UserUnits, now time.Time, runner *Runner, id int64, claim string, running bool) (*Run, error) {
	var out *Run
	late := false
	err := units.Write(ctx, func(u UserUnit) error {
		rt := u.RunTx()
		r, err := heldRun(ctx, rt, runner, id, claim)
		if err != nil {
			return err
		}
		i, _, err := rt.RunIssueOf(ctx, r.Task)
		if err != nil {
			return err
		}
		to := r.State
		switch {
		case r.State == RunLost:
			ok, err := mayReturn(ctx, u, r, i.Key, now)
			if err != nil {
				return err
			}
			if !ok {
				late = true
				_, err := rt.EndRun(ctx, id, RunLost, RunStopped, RunNoteLate, r.StoppedBy, stampOf(now))
				return err
			}
			switch {
			case r.StoppedBy != "":
				to = RunStopping
			case running || r.RunningAt != "":
				to = RunRunning
			default:
				to = RunClaimed
			}
		case !r.Held():
			return i18n.Conflict("err.runs.ended")
		case r.State == RunClaimed && running:
			to = RunRunning
		}
		began := ""
		if running && r.RunningAt == "" {
			began = stampOf(now)
		}
		ok, err := rt.BeatRun(ctx, id, r.State, to, began, stampOf(now.Add(RunLease)))
		if err != nil {
			return err
		}
		if !ok {
			return i18n.Conflict("err.runs.ended")
		}
		if _, err := holdName(ctx, u.AgentTx(), r.Agent, i.Key, now); err != nil {
			return err
		}
		out, _, err = rt.RunByID(ctx, id)
		return err
	})
	if err == nil && late {
		err = i18n.Conflict("err.runs.ended")
	}
	return out, err
}

// FinishRun — итог от программы. Первый записанный итог остаётся: повтор возвращает его же. Неудача после
// «Остановить» — это остановка.
func FinishRun(ctx context.Context, units UserUnits, now time.Time, runner *Runner, id int64, claim, outcome, reason string) (*Run, error) {
	if outcome != RunDone && outcome != RunFailed && outcome != RunStopped {
		return nil, i18n.Invalid("err.runs.outcome")
	}
	var out *Run
	err := units.Write(ctx, func(u UserUnit) error {
		rt := u.RunTx()
		r, err := heldRun(ctx, rt, runner, id, claim)
		if err != nil {
			return err
		}
		if r.Held() || r.State == RunLost {
			if outcome == RunFailed && r.StoppedBy != "" {
				outcome = RunStopped
			}
			if _, err := rt.EndRun(ctx, id, r.State, outcome, CleanRunNote(reason), r.StoppedBy, stampOf(now)); err != nil {
				return err
			}
			i, _, err := rt.RunIssueOf(ctx, r.Task)
			if err != nil {
				return err
			}
			// Имя потерянного запуска уже могло перейти к его повтору.
			if _, active, err := rt.ActiveRun(ctx, r.Task); err != nil {
				return err
			} else if !active {
				if err := returnName(ctx, u.AgentTx(), r.Agent, i.Key); err != nil {
					return err
				}
			}
		}
		out, _, err = rt.RunByID(ctx, id)
		return err
	})
	return out, err
}

// DeferRun — программа откладывает ждущий запуск: он ждёт дальше, причина видна в карточке.
func DeferRun(ctx context.Context, units UserUnits, runner *Runner, id int64, reason string) error {
	return units.Write(ctx, func(u UserUnit) error {
		rt := u.RunTx()
		r, err := runnerRun(ctx, rt, runner, id)
		if err != nil {
			return err
		}
		if r.State != RunQueued {
			return i18n.Conflict("err.runs.taken")
		}
		return rt.SetRunNote(ctx, id, CleanRunNote(reason))
	})
}

// CleanRunNote — причина от программы: одна строка без управляющих знаков; ключом каталога она стать не может.
func CleanRunNote(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == unicode.ReplacementChar {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimLeft(strings.Join(strings.Fields(s), " "), RunNotePrefix+" ")
	if r := []rune(s); len(r) > maxRunNote {
		s = string(r[:maxRunNote])
	}
	return s
}

// ReadTaskRuns — последние запуски карточки; видимость карточки проверяет вызывающий.
func ReadTaskRuns(ctx context.Context, r RunRepo, task int64) ([]*Run, error) {
	return r.TaskRuns(ctx, task, maxRunsShown)
}

// ClaimableRuns — что программа может взять сейчас и что она ведёт.
func ClaimableRuns(ctx context.Context, r RunRepo, runner *Runner) (queued, mine []*Run, err error) {
	if mine, err = r.RunnerRuns(ctx, runner.ID); err != nil {
		return nil, nil, err
	}
	all, err := r.QueuedRuns(ctx)
	if err != nil {
		return nil, nil, err
	}
	free := map[string]bool{}
	for _, p := range runner.Projects {
		s, err := r.LaunchOf(ctx, p)
		if err != nil {
			return nil, nil, err
		}
		if !s.Enabled {
			continue
		}
		n, err := r.Working(ctx, p)
		if err != nil {
			return nil, nil, err
		}
		free[p] = n < s.Limit
	}
	for _, x := range all {
		if free[x.Project] {
			queued = append(queued, x)
		}
	}
	return queued, mine, nil
}
