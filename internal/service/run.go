package service

import (
	"context"
	"errors"
	"log"
	"slices"
	"sort"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// RunService — запуск агентов из карточки: действия человека, запросы программы запуска и уборка просроченных.
// Правила — internal/issue/run.go; договор — docs/agent-launch.md.
type RunService struct {
	repo     issue.RunRepo
	units    issue.UserUnits
	users    issue.UserRepo
	sessions issue.SessionRepo
	agents   issue.AgentRepo
	projects issue.ProjectRepo
	tasks    *TaskService
	acl      Access
	now      func() time.Time
	started  time.Time
	hub      *runHub
}

func NewRunService(repo issue.RunRepo, units issue.UserUnits, users issue.UserRepo, sessions issue.SessionRepo,
	agents issue.AgentRepo, projects issue.ProjectRepo, tasks *TaskService, acl Access, now func() time.Time) *RunService {
	return &RunService{repo: repo, units: units, users: users, sessions: sessions, agents: agents, projects: projects,
		tasks: tasks, acl: acl, now: now, started: now(), hub: newRunHub()}
}

func (s *Service) Runs() *RunService { return s.runs }

type browserSessionKey struct{}

// WithBrowserSession отмечает запрос номером живого входа в браузере. Кладёт его только проверка cookie: по нему и
// больше ни по чему запуск узнаёт человека.
func WithBrowserSession(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, browserSessionKey{}, id)
}

func (s *RunService) person(ctx context.Context) (issue.Person, error) {
	id, _ := ctx.Value(browserSessionKey{}).(string)
	return issue.PersonOf(ctx, s.sessions, s.users, s.repo, id, time.Now())
}

// isPersonRefusal — запрос не от человека, которому можно запускать.
func isPersonRefusal(err error) bool { return errors.Is(err, i18n.ErrForbidden) }

// Launch — «Запустить»: имя агента или роль.
func (s *RunService) Launch(ctx context.Context, task int64, agent, role string) (*RunDTO, error) {
	p, err := s.person(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.tasks.Get(ctx, task); err != nil {
		return nil, err
	}
	r, err := issue.Launch(ctx, s.units, p, s.now(), task, issue.LaunchInput{Agent: agent, Role: role})
	return s.launched(r, err)
}

func (s *RunService) launched(r *issue.Run, err error) (*RunDTO, error) {
	if err != nil {
		return nil, err
	}
	s.hub.wake()
	return runDTO(r), nil
}

// Assigned — исполнителя одной карточки сменили правкой. Запускает, только если правил человек из браузера, которому
// это можно: остальные записи доски исполнителя меняют и ничего не поднимают.
func (s *RunService) Assigned(ctx context.Context, task int64, assignee string) error {
	p, err := s.person(ctx)
	if isPersonRefusal(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := issue.Assigned(ctx, s.units, p, s.now(), task, assignee); err != nil {
		return err
	}
	s.hub.wake()
	return nil
}

// taskRun — запуск видимой читающему карточки.
func (s *RunService) taskRun(ctx context.Context, task, id int64) (*issue.Run, error) {
	if _, err := s.tasks.Get(ctx, task); err != nil {
		return nil, err
	}
	r, found, err := s.repo.RunByID(ctx, id)
	if err == nil && (!found || r.Task != task) {
		err = i18n.NotFound("err.nf.run", id)
	}
	return r, err
}

func (s *RunService) Stop(ctx context.Context, task, id int64) error {
	p, err := s.person(ctx)
	if err != nil {
		return err
	}
	if _, err := s.taskRun(ctx, task, id); err != nil {
		return err
	}
	if err := issue.StopRun(ctx, s.units, p, s.now(), id); err != nil {
		return err
	}
	s.hub.wake()
	return nil
}

func (s *RunService) Retry(ctx context.Context, task, id int64) (*RunDTO, error) {
	p, err := s.person(ctx)
	if err != nil {
		return nil, err
	}
	old, err := s.taskRun(ctx, task, id)
	if err != nil {
		return nil, err
	}
	return s.launched(issue.RetryRun(ctx, s.units, p, s.now(), old))
}

// ForTask — запуски карточки и что с ними может сделать читающий.
func (s *RunService) ForTask(ctx context.Context, task int64) (*IssueRunsDTO, error) {
	t, err := s.tasks.Get(ctx, task)
	if err != nil {
		return nil, err
	}
	return s.ForSeen(ctx, task, t.Project)
}

// ForSeen — то же для карточки, которую читающему уже показали.
func (s *RunService) ForSeen(ctx context.Context, task int64, project string) (*IssueRunsDTO, error) {
	set, err := s.repo.LaunchOf(ctx, project)
	if err != nil {
		return nil, err
	}
	runs, err := issue.ReadTaskRuns(ctx, s.repo, task)
	if err != nil {
		return nil, err
	}
	if !set.Enabled && len(runs) == 0 {
		return &IssueRunsDTO{Runs: []*RunDTO{}}, nil
	}
	out := &IssueRunsDTO{Enabled: set.Enabled, Runs: []*RunDTO{}}
	for _, r := range runs {
		out.Runs = append(out.Runs, runDTO(r))
	}
	if out.CanLaunch, out.Refusal, err = s.mayLaunch(ctx); err != nil || !set.Enabled {
		return out, err
	}
	busy, err := s.repo.Working(ctx, project)
	if err != nil {
		return nil, err
	}
	out.Full = busy >= set.Limit
	rs, err := s.repo.Runners(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		if slices.Contains(r.Projects, project) {
			out.Runners++
			if s.hub.connected(r.ID, s.now()) {
				out.Connected++
			}
		}
	}
	if !out.CanLaunch {
		return out, nil
	}
	all, err := s.agents.Agents(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range all {
		if a.Disabled || a.AliasOf != 0 {
			continue
		}
		out.Agents = append(out.Agents, a.Name)
		if a.Role != "" && !slices.Contains(out.Roles, a.Role) {
			out.Roles = append(out.Roles, a.Role)
		}
	}
	sort.Strings(out.Roles)
	return out, nil
}

// mayLaunch — вправе ли читающий запускать; refusal — чего не хватает администратору.
func (s *RunService) mayLaunch(ctx context.Context) (ok bool, refusal string, err error) {
	_, err = s.person(ctx)
	if !isPersonRefusal(err) {
		return err == nil, "", err
	}
	var m *i18n.MsgError
	if errors.As(err, &m) {
		switch m.Key {
		case "err.runs.owner_password":
			refusal = RefusalPassword
		case "err.runs.not_allowed":
			refusal = RefusalAllow
		}
	}
	return false, refusal, nil
}

// Marks — отметки карточек доски: идущий, потерянный или неудавшийся последний запуск. Невидимых карточек среди
// показанных нет, поэтому отдаются все.
func (s *RunService) Marks(ctx context.Context) (map[int64]*RunDTO, error) {
	rs, err := s.repo.OpenRuns(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]*RunDTO, len(rs))
	for _, r := range rs {
		out[r.Task] = runDTO(r)
	}
	return out, nil
}

func (s *RunService) project(ctx context.Context, key string) error {
	if err := issue.RequireAdmin(s.acl.IsAdmin(ctx)); err != nil {
		return err
	}
	return issue.RequireProject(ctx, s.projects, key, func(k string) bool { return s.acl.CanSee(ctx, k) })
}

// changer — человек, меняющий запуск в проекте.
func (s *RunService) changer(ctx context.Context, key string) (issue.Person, error) {
	p, err := s.person(ctx)
	if err != nil {
		return p, err
	}
	return p, s.project(ctx, key)
}

// Settings — запуск в проекте и программы; только администратору.
func (s *RunService) Settings(ctx context.Context, key string) (*LaunchSettingsDTO, error) {
	if err := s.project(ctx, key); err != nil {
		return nil, err
	}
	set, err := s.repo.LaunchOf(ctx, key)
	if err != nil {
		return nil, err
	}
	out := &LaunchSettingsDTO{Enabled: set.Enabled, Limit: set.Limit, MaxLimit: issue.MaxRunLimit, Runners: []*RunnerDTO{}}
	if out.CanChange, out.Refusal, err = s.mayLaunch(ctx); err != nil {
		return nil, err
	}
	rs, err := s.repo.Runners(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range rs {
		out.Runners = append(out.Runners, s.runnerDTO(r, key))
	}
	if len(rs) == 0 {
		if out.RestoredAt, err = s.repo.RestoredAt(ctx); err != nil {
			return nil, err
		}
	}
	return out, s.launchers(ctx, out)
}

// launchers — администраторы, которым владелец разрешает или не разрешает запускать.
func (s *RunService) launchers(ctx context.Context, out *LaunchSettingsDTO) error {
	if out.CanChange {
		p, err := s.person(ctx)
		if err != nil {
			return err
		}
		out.CanAllow = p.Owner()
	}
	us, err := s.users.Users(ctx)
	if err != nil {
		return err
	}
	allowed, err := s.repo.Launchers(ctx)
	if err != nil {
		return err
	}
	out.People = []LauncherDTO{}
	for _, u := range us {
		if u.Kind == issue.KindHuman && !u.Disabled && issue.GlobalAdmin(u.Role, u.Kind) {
			out.People = append(out.People, LauncherDTO{ID: u.ID, Username: u.Username, Name: u.Name, Allowed: allowed[u.ID]})
		}
	}
	return nil
}

// SetLauncher — владелец разрешает администратору запускать агентов или снимает разрешение.
func (s *RunService) SetLauncher(ctx context.Context, user int64, on bool) error {
	p, err := s.person(ctx)
	if err != nil {
		return err
	}
	return issue.SetLauncher(ctx, s.units, p, s.now(), user, on)
}

// Settle вызывают один раз при старте, до первого запроса: база могла прийти из копии.
func (s *RunService) Settle(ctx context.Context) (restored bool, err error) {
	return issue.SettleLaunch(ctx, s.units, s.now())
}

// MarkRestored отмечает базу восстановленной из копии, которую сняла не доска.
func (s *RunService) MarkRestored(ctx context.Context) error { return issue.MarkRestored(ctx, s.units) }

func (s *RunService) runnerDTO(r *issue.Runner, project string) *RunnerDTO {
	d := &RunnerDTO{ID: r.ID, Name: r.Name, Prefix: r.Prefix, Projects: r.Projects, CreatedBy: r.CreatedBy,
		CreatedAt: r.CreatedAt, LastSeenAt: r.LastSeenAt, Connected: s.hub.connected(r.ID, s.now()), Here: slices.Contains(r.Projects, project)}
	if d.Projects == nil {
		d.Projects = []string{}
	}
	return d
}

func (s *RunService) SetSettings(ctx context.Context, key string, enabled bool, limit int) (*LaunchSettingsDTO, error) {
	p, err := s.changer(ctx, key)
	if err != nil {
		return nil, err
	}
	if err := issue.SetLaunch(ctx, s.units, p, s.now(), issue.LaunchSettings{Project: key, Enabled: enabled, Limit: limit}); err != nil {
		return nil, err
	}
	s.hub.wake()
	return s.Settings(ctx, key)
}

// CreateRunner заводит программу запуска для проекта; ответ — единственное место, где виден её токен.
func (s *RunService) CreateRunner(ctx context.Context, key, name string) (*IssuedRunnerDTO, error) {
	p, err := s.changer(ctx, key)
	if err != nil {
		return nil, err
	}
	r, token, err := issue.CreateRunner(ctx, s.units, p, s.now(), name, key)
	if err != nil {
		return nil, err
	}
	return &IssuedRunnerDTO{RunnerDTO: *s.runnerDTO(r, key), Token: token}, nil
}

func (s *RunService) SetRunnerProject(ctx context.Context, key string, runner int64, on bool) error {
	p, err := s.changer(ctx, key)
	if err != nil {
		return err
	}
	if err := issue.SetRunnerProject(ctx, s.units, p, runner, key, on); err != nil {
		return err
	}
	s.hub.wake()
	return nil
}

func (s *RunService) RevokeRunner(ctx context.Context, runner int64) error {
	p, err := s.person(ctx)
	if err != nil {
		return err
	}
	if err := issue.RevokeRunner(ctx, s.units, p, s.now(), runner); err != nil {
		return err
	}
	s.hub.wake() // поток перечитает токен и закроется
	return nil
}

// Runner — программа, вошедшая по своему токену.
type Runner struct{ m *issue.Runner }

func (r *Runner) ID() int64 { return r.m.ID }

// ErrRunnerToken — токен не годится; любая другая ошибка RunnerByToken — сбой доски, а не отказ.
var ErrRunnerToken = issue.ErrRunnerToken

func (s *RunService) RunnerByToken(ctx context.Context, raw string) (*Runner, error) {
	r, err := issue.RunnerByToken(ctx, s.units, s.repo, raw, s.now())
	if err != nil {
		return nil, err
	}
	s.hub.heard(r.ID, s.now())
	return &Runner{r}, nil
}

// RunnerValid — токен подключённой программы ещё не отозван; сбой чтения отзывом не считается.
func (s *RunService) RunnerValid(ctx context.Context, r *Runner) bool {
	x, found, err := s.repo.RunnerByID(ctx, r.m.ID)
	return err != nil || found && x.RevokedAt == ""
}

// Subscribe подключает программу к сигналам.
func (s *RunService) Subscribe(r *Runner) *RunnerStream { return s.hub.subscribe(r.m.ID) }

// Close отпускает потоки: доска останавливается.
func (s *RunService) Close() { s.hub.close() }

func (s *RunService) runnerRun(ctx context.Context, r *Runner, x *issue.Run) (*RunnerRunDTO, error) {
	i, _, err := s.repo.RunIssueOf(ctx, x.Task)
	d := &RunnerRunDTO{ID: x.ID, Issue: i.Key, Project: x.Project, Agent: x.Agent, Role: x.Role, State: x.State, Mine: x.Runner == r.m.ID}
	if until, perr := time.Parse(issue.TimeLayout, x.Lease); perr == nil {
		d.LeaseLeft = max(int(until.Sub(s.now()).Seconds()), 0)
	}
	return d, err
}

// RunnerRuns — что программа может взять и что ведёт.
func (s *RunService) RunnerRuns(ctx context.Context, r *Runner) ([]*RunnerRunDTO, error) {
	s.sweep(ctx)
	queued, mine, err := issue.ClaimableRuns(ctx, s.repo, r.m)
	if err != nil {
		return nil, err
	}
	out := []*RunnerRunDTO{}
	for _, x := range append(queued, mine...) {
		d, err := s.runnerRun(ctx, r, x)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

func (s *RunService) Claim(ctx context.Context, r *Runner, id int64, claim string) (*RunnerRunDTO, error) {
	return s.runnerDid(ctx, r)(issue.ClaimRun(ctx, s.units, s.now(), r.m, id, claim))
}

func (s *RunService) Beat(ctx context.Context, r *Runner, id int64, claim string, running bool) (*RunnerRunDTO, error) {
	return s.runnerDid(ctx, r)(issue.BeatRun(ctx, s.units, s.now(), r.m, id, claim, running))
}

func (s *RunService) Finish(ctx context.Context, r *Runner, id int64, claim, outcome, reason string) (*RunnerRunDTO, error) {
	out, err := s.runnerDid(ctx, r)(issue.FinishRun(ctx, s.units, s.now(), r.m, id, claim, outcome, reason))
	if err == nil {
		s.hub.wake() // освободились место в пределе и имя
	}
	return out, err
}

func (s *RunService) runnerDid(ctx context.Context, r *Runner) func(*issue.Run, error) (*RunnerRunDTO, error) {
	return func(x *issue.Run, err error) (*RunnerRunDTO, error) {
		if err != nil {
			return nil, err
		}
		return s.runnerRun(ctx, r, x)
	}
}

func (s *RunService) Defer(ctx context.Context, r *Runner, id int64, reason string) error {
	return issue.DeferRun(ctx, s.units, r.m, id, reason)
}

// sweep снимает просроченные запуски. Первые RunLease после старта доски потерянным никто не становится: пока она не
// отвечала, отмечаться было некому.
func (s *RunService) sweep(ctx context.Context) {
	now := s.now()
	changed, err := issue.SweepRuns(ctx, s.units, s.repo, now, now.Sub(s.started) >= issue.RunLease)
	if err != nil {
		if !i18n.Abandoned(ctx, err) {
			log.Printf("запуски агентов: просроченные не сняты: %v", err)
		}
		return
	}
	if changed {
		s.hub.wake()
	}
}

// Loop снимает просроченные запуски, пока жив ctx.
func (s *RunService) Loop(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.sweep(ctx)
		}
	}
}
