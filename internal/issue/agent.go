package issue

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Пул агентов: роль — поле строки агента, выдача имени — срок (lease) с карточкой. Псевдоним — лишнее имя после
// объединения: запись под ним подписывается основным агентом.

const (
	// DefaultLeaseMinutes — срок выдачи имени, пока настройка доски не задана.
	DefaultLeaseMinutes = 60
	maxLeaseMinutes     = 7 * 24 * 60
	maxLeaseCard        = 40
)

var agentRoleRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// Agent — строка агента со сведениями пула. LeasedUntil пуст — имя не выдано (не выдавалось или возвращено).
type Agent struct {
	ID          int64
	Name        string
	Role        string // роль в пуле; пусто — в пуле не участвует
	Admin       bool   // глобальная роль администратора
	Disabled    bool
	AliasOf     int64
	LeasedUntil string
	LeaseCard   string
}

// Busy — имя выдано и срок не вышел.
func (a *Agent) Busy(now time.Time) bool {
	return a.LeasedUntil != "" && a.LeasedUntil > now.UTC().Format(TimeLayout)
}

// AgentFacts — что завязано на строке агента: по нему решают об объединении и удалении.
type AgentFacts struct {
	Entries   int
	OpenTasks int
	Tokens    int // действующие
	Groups    int
	Projects  []string // проекты с ролью
}

// OpenTasksOf — открытые задачи на имени агента и всех его псевдонимах: после объединения задачи остаются на них.
func OpenTasksOf(id int64, all []*Agent, facts map[int64]AgentFacts) int {
	n := facts[id].OpenTasks
	for _, x := range all {
		if x.AliasOf == id {
			n += facts[x.ID].OpenTasks
		}
	}
	return n
}

// Lease — выданное имя.
type Lease struct {
	Name, Role, Card, Until string
}

// SignerName — под каким именем ляжет запись по общему токену. Неизвестное имя и отключённый агент — отказ (строку
// никто не заводит), псевдоним подписывается основным агентом; человек (при разрешённой записи за него) — как есть.
func SignerName(ctx context.Context, r AgentRepo, users UserRepo, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || NormAssignee(name) == Owner() {
		return name, nil
	}
	a, found, err := r.AgentByName(ctx, name)
	if err != nil {
		return "", err
	}
	if !found {
		if _, user, err := users.UserByName(ctx, NormUsername(name)); err != nil || user {
			return name, err
		}
		return "", i18n.Forbidden("err.agents.unknown_author", name)
	}
	if a.Disabled {
		return "", i18n.Forbidden("err.agents.disabled", name)
	}
	if a.AliasOf != 0 {
		main, found, err := r.AgentByID(ctx, a.AliasOf)
		if err != nil {
			return "", err
		}
		if !found || main.Disabled {
			return "", i18n.Forbidden("err.agents.disabled", name)
		}
		return main.Name, nil
	}
	return name, nil
}

// runLease — имя уже взято запуском этой же карточки: агент, поднятый запуском, спрашивает своё имя.
func runLease(ctx context.Context, rt RunRepo, a *Agent, card string) (*Lease, error) {
	r, found, err := rt.AgentRun(ctx, a.Name)
	if err != nil || !found {
		return nil, err
	}
	i, found, err := rt.RunIssueOf(ctx, r.Task)
	if err != nil || !found || !strings.EqualFold(i.Key, card) {
		return nil, err
	}
	return &Lease{Name: a.Name, Role: a.Role, Card: i.Key, Until: r.Lease}, nil
}

// ClaimAgent выдаёт свободное имя роли: сначала то, что держало эту карточку, затем давно свободное. Выбор и
// запись — одна транзакция, а запись условна (TakeLease), поэтому двое одно имя не получат.
func ClaimAgent(ctx context.Context, units UserUnits, now time.Time, role, card, name string) (*Lease, error) {
	role, name, card = strings.ToLower(strings.TrimSpace(role)), strings.TrimSpace(name), strings.TrimSpace(card)
	if !agentRoleRE.MatchString(role) {
		return nil, i18n.Invalid("err.agents.role")
	}
	if len(card) > maxLeaseCard {
		return nil, i18n.Invalid("err.agents.card")
	}
	var out *Lease
	err := units.Write(ctx, func(u UserUnit) error {
		at := u.AgentTx()
		minutes, err := at.LeaseMinutes(ctx)
		if err != nil {
			return err
		}
		pool, err := at.Pool(ctx, role)
		if err != nil {
			return err
		}
		if len(pool) == 0 {
			return i18n.Conflict("err.agents.no_role", role)
		}
		stamp := now.UTC().Format(TimeLayout)
		until := now.Add(time.Duration(minutes) * time.Minute).UTC().Format(TimeLayout)
		var named *Agent
		for _, a := range pool {
			if a.Name == name {
				named = a
			}
		}
		if name != "" && named == nil {
			return i18n.NotFound("err.agents.not_in_role", name, role)
		}
		if named != nil && card != "" {
			l, err := runLease(ctx, u.RunTx(), named, card)
			if err != nil || l != nil {
				out = l
				return err
			}
		}
		order := pool
		if named != nil {
			order = []*Agent{named}
		} else if card != "" {
			order = nil
			for _, a := range pool {
				if strings.EqualFold(a.LeaseCard, card) {
					order = append(order, a)
				}
			}
			for _, a := range pool {
				if !strings.EqualFold(a.LeaseCard, card) {
					order = append(order, a)
				}
			}
		}
		for _, a := range order {
			ok, err := at.TakeLease(ctx, a.ID, stamp, until, card)
			if err != nil {
				return err
			}
			if ok {
				out = &Lease{Name: a.Name, Role: role, Card: card, Until: until}
				return nil
			}
		}
		// Перечитываем: имя могли занять после первого чтения, а в отказе нужны его карточка и срок.
		if pool, err = at.Pool(ctx, role); err != nil {
			return err
		}
		var busy []string
		for _, a := range pool {
			if named != nil && a.ID != named.ID {
				continue
			}
			c := a.LeaseCard
			if c == "" {
				c = "-"
			}
			busy = append(busy, fmt.Sprintf("%s (%s, %s)", a.Name, c, a.LeasedUntil))
		}
		return i18n.Conflict("err.agents.all_busy", role, strings.Join(busy, "; "))
	})
	return out, err
}

// ReleaseAgent освобождает имя сразу; audit — освободил администратор (это настройка, а не работа агента).
func ReleaseAgent(ctx context.Context, units UserUnits, name string, audit bool) error {
	name = strings.TrimSpace(name)
	return units.Write(ctx, func(u UserUnit) error {
		at := u.AgentTx()
		a, found, err := at.AgentByName(ctx, name)
		if err != nil {
			return err
		}
		if !found {
			return i18n.NotFound("err.nf.user", name)
		}
		if err := at.DropLease(ctx, a.ID); err != nil {
			return err
		}
		if !audit {
			return nil
		}
		return u.Audit(ctx, AuditWho(ctx), fmt.Sprintf("user:%d", a.ID), Ev("au.agent_released", a.Name))
	})
}

// TouchLease продлевает действующую выдачу после записи под именем. Истёкшую не оживляет: имя уже вправе взять
// другой. Свежую (продлена меньше минуты назад) не переписывает.
func TouchLease(ctx context.Context, units UserUnits, r AgentRepo, now time.Time, name string) error {
	a, found, err := r.AgentByName(ctx, strings.TrimSpace(name))
	if err != nil || !found || !a.Busy(now) {
		return err
	}
	minutes, err := r.LeaseMinutes(ctx)
	if err != nil {
		return err
	}
	until := now.Add(time.Duration(minutes) * time.Minute)
	if a.LeasedUntil >= until.Add(-time.Minute).UTC().Format(TimeLayout) {
		return nil
	}
	return units.Write(ctx, func(u UserUnit) error {
		return u.AgentTx().ExtendLease(ctx, a.ID, now.UTC().Format(TimeLayout), until.UTC().Format(TimeLayout))
	})
}

// SetLeaseMinutes — срок выдачи имени (настройка доски).
func SetLeaseMinutes(ctx context.Context, units UserUnits, minutes int) error {
	if minutes < 1 || minutes > maxLeaseMinutes {
		return i18n.Invalid("err.agents.lease_minutes", maxLeaseMinutes)
	}
	return units.Write(ctx, func(u UserUnit) error {
		if err := u.AgentTx().PutLeaseMinutes(ctx, minutes); err != nil {
			return err
		}
		return u.Audit(ctx, AuditWho(ctx), "agents", Ev("au.agent_lease", minutes))
	})
}

// SetAgentRole задаёт роль агента в пуле; пустая — вывести из пула (выдача снимается).
func SetAgentRole(ctx context.Context, units UserUnits, id int64, role string) error {
	role = strings.ToLower(strings.TrimSpace(role))
	if role != "" && !agentRoleRE.MatchString(role) {
		return i18n.Invalid("err.agents.role")
	}
	return units.Write(ctx, func(u UserUnit) error {
		at := u.AgentTx()
		a, found, err := at.AgentByID(ctx, id)
		if err != nil {
			return err
		}
		if !found {
			return i18n.Invalid("err.agents.not_agent")
		}
		if a.AliasOf != 0 {
			return i18n.Conflict("err.agents.alias", a.Name)
		}
		if err := at.PutRole(ctx, id, role); err != nil {
			return err
		}
		if role == "" {
			if err := at.DropLease(ctx, id); err != nil {
				return err
			}
		}
		return u.Audit(ctx, AuditWho(ctx), fmt.Sprintf("user:%d", id), Ev("au.agent_role", a.Name, role))
	})
}

// Действия чистки справочника.
const (
	CleanupMerge  = "merge"
	CleanupDelete = "delete"
)

// CleanupInput — чистка справочника: что сделать с какими агентами; DryRun — только показать.
type CleanupInput struct {
	Action string
	IDs    []int64
	Into   int64
	DryRun bool
}

// CleanupItem — что изменится с одним агентом. Blocked не пуст — действие над ним невозможно.
type CleanupItem struct {
	ID      int64
	Name    string
	Facts   AgentFacts
	Aliases []string
	Blocked []i18n.M
}

// CleanupPlan — предпросмотр; он же итог выполненного действия.
type CleanupPlan struct {
	Action string
	Into   string
	Items  []CleanupItem
}

// CleanupAgents объединяет или удаляет агентов — все или ни одного. Людей и владельца не касается, историю и
// тексты не переписывает.
func CleanupAgents(ctx context.Context, units UserUnits, now time.Time, in CleanupInput) (*CleanupPlan, error) {
	if in.Action != CleanupMerge && in.Action != CleanupDelete {
		return nil, i18n.Invalid("err.agents.action")
	}
	if len(in.IDs) == 0 {
		return nil, i18n.Invalid("err.agents.nothing")
	}
	plan := &CleanupPlan{Action: in.Action}
	err := units.Write(ctx, func(u UserUnit) error {
		at := u.AgentTx()
		agents := map[int64]*Agent{}
		all, err := at.Agents(ctx)
		if err != nil {
			return err
		}
		for _, a := range all {
			agents[a.ID] = a
		}
		var main *Agent
		if in.Action == CleanupMerge {
			main = agents[in.Into]
			if main == nil || main.AliasOf != 0 || main.Disabled {
				return i18n.Invalid("err.agents.merge_target")
			}
			plan.Into = main.Name
		}
		seen := map[int64]bool{}
		var targets []*Agent
		for _, id := range in.IDs {
			a := agents[id]
			switch {
			case a == nil:
				return i18n.Invalid("err.agents.not_agent")
			case main != nil && id == main.ID:
				return i18n.Invalid("err.agents.merge_target")
			case a.Admin && !byOwner(ctx):
				return i18n.Forbidden("err.users.agent_admin")
			}
			if !seen[id] {
				seen[id] = true
				targets = append(targets, a)
			}
		}
		facts, err := at.Facts(ctx, now.UTC().Format(TimeLayout))
		if err != nil {
			return err
		}
		blocked := false
		for _, a := range targets {
			f := facts[a.ID]
			f.OpenTasks = OpenTasksOf(a.ID, all, facts)
			it := CleanupItem{ID: a.ID, Name: a.Name, Facts: f}
			for _, x := range all {
				if x.AliasOf == a.ID {
					it.Aliases = append(it.Aliases, x.Name)
				}
			}
			if f.Tokens > 0 {
				it.Blocked = append(it.Blocked, Ev("agents.blocked.tokens", f.Tokens))
			}
			if in.Action == CleanupDelete && f.OpenTasks > 0 {
				it.Blocked = append(it.Blocked, Ev("agents.blocked.tasks", f.OpenTasks))
			}
			if a.Busy(now) {
				it.Blocked = append(it.Blocked, Ev("agents.blocked.busy", a.LeasedUntil))
			}
			blocked = blocked || len(it.Blocked) > 0
			plan.Items = append(plan.Items, it)
		}
		if in.DryRun {
			return nil
		}
		if blocked {
			return i18n.Conflict("err.agents.blocked")
		}
		for i, a := range targets {
			subject := fmt.Sprintf("user:%d", a.ID)
			if main != nil {
				if err := at.MakeAlias(ctx, a.ID, main.ID); err != nil {
					return err
				}
				if err := u.Audit(ctx, AuditWho(ctx), subject, Ev("au.agent_merged", a.Name, main.Name)); err != nil {
					return err
				}
				continue
			}
			// Псевдонимы удаляемого уходят с ним: иначе их имена снова стали бы самостоятельными агентами.
			for _, x := range all {
				if x.AliasOf == a.ID && !seen[x.ID] {
					if err := at.DeleteAgent(ctx, x.ID); err != nil {
						return err
					}
				}
			}
			if err := at.DeleteAgent(ctx, a.ID); err != nil {
				return err
			}
			if err := u.Audit(ctx, AuditWho(ctx), subject, Ev("au.agent_deleted", a.Name, strings.Join(plan.Items[i].Aliases, ", "))); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return plan, nil
}
