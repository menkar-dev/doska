package issue

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// An alias is a name left over from a merge; what it writes is signed by the main agent.

const (
	DefaultLeaseMinutes = 60
	maxLeaseMinutes     = 7 * 24 * 60
	maxLeaseCard        = 40
)

var agentRoleRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

type Agent struct {
	ID          int64
	Name        string
	Role        string // empty: not in the pool
	Admin       bool
	Disabled    bool
	AliasOf     int64
	LeasedUntil string
	LeaseCard   string
}

func (a *Agent) Busy(now time.Time) bool {
	return a.LeasedUntil != "" && a.LeasedUntil > now.UTC().Format(TimeLayout)
}

type AgentFacts struct {
	Entries   int
	OpenTasks int
	Tokens    int
	Groups    int
	Projects  []string
}

// After a merge the issues stay on the aliases.
func OpenTasksOf(id int64, all []*Agent, facts map[int64]AgentFacts) int {
	n := facts[id].OpenTasks
	for _, x := range all {
		if x.AliasOf == id {
			n += facts[x.ID].OpenTasks
		}
	}
	return n
}

type Lease struct {
	Name, Role, Card, Until string
}

// An unknown or disabled agent is refused; no row is created for it.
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

// The lease write is conditional (TakeLease), so two callers never get the same name.
func ClaimAgent(ctx context.Context, units UserUnits, now time.Time, role, card, name string) (*Lease, error) {
	role, name, card, err := claimArgs(role, card, name)
	if err != nil {
		return nil, err
	}
	session := AgentSessionOf(ctx)
	var out *Lease
	err = units.Write(ctx, func(u UserUnit) error {
		at := u.AgentTx()
		minutes, err := at.LeaseMinutes(ctx)
		if err != nil {
			return err
		}
		until := now.Add(time.Duration(minutes) * time.Minute).UTC().Format(TimeLayout)
		if session != 0 {
			s, found, err := at.AgentSessionByID(ctx, session)
			if err != nil {
				return err
			}
			if !found {
				return i18n.NotFound("err.nf.token", session)
			}
			until = s.ExpiresAt
		}
		_, lease, busy, err := claimName(ctx, u, now, role, card, name, until, session, session != 0)
		if err != nil {
			return err
		}
		if lease == nil {
			return i18n.Conflict("err.agents.all_busy", role, strings.Join(busy, "; "))
		}
		out = lease
		return nil
	})
	return out, err
}

// A nil lease with a nil error — every candidate is busy. noAdmin is set for whoever acts through the
// issuing secret: an administrator agent is never handed to it.
func claimName(ctx context.Context, u UserUnit, now time.Time, role, card, name, until string, session int64, noAdmin bool) (*Agent, *Lease, []string, error) {
	at := u.AgentTx()
	pool, err := at.Pool(ctx, role)
	if err != nil {
		return nil, nil, nil, err
	}
	if noAdmin {
		pool = slices.DeleteFunc(pool, func(a *Agent) bool { return a.Admin })
	}
	if len(pool) == 0 {
		return nil, nil, nil, i18n.Conflict("err.agents.no_role", role)
	}
	stamp := now.UTC().Format(TimeLayout)
	var named *Agent
	for _, a := range pool {
		if a.Name == name {
			named = a
		}
	}
	if name != "" && named == nil {
		return nil, nil, nil, i18n.NotFound("err.agents.not_in_role", name, role)
	}
	if named != nil && session != 0 {
		held, err := at.SessionAgents(ctx, session, stamp)
		if err != nil {
			return nil, nil, nil, err
		}
		for _, a := range held {
			if a.ID == named.ID {
				return a, &Lease{Name: a.Name, Role: role, Card: a.LeaseCard, Until: a.LeasedUntil}, nil, nil
			}
		}
	}
	if named != nil && card != "" {
		l, err := runLease(ctx, u.RunTx(), named, card)
		if err != nil {
			return nil, nil, nil, err
		}
		if l != nil {
			if session != 0 {
				bound, err := at.BindLease(ctx, named.ID, session, stamp, until)
				if err != nil || !bound {
					return nil, nil, []string{fmt.Sprintf("%s (%s, %s)", named.Name, card, named.LeasedUntil)}, err
				}
			}
			return named, l, nil, nil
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
		ok, err := at.TakeLease(ctx, a.ID, stamp, until, card, session)
		if err != nil {
			return nil, nil, nil, err
		}
		if ok {
			return a, &Lease{Name: a.Name, Role: role, Card: card, Until: until}, nil, nil
		}
	}
	// The name may have been taken since the first read.
	if pool, err = at.Pool(ctx, role); err != nil {
		return nil, nil, nil, err
	}
	var busy []string
	for _, a := range pool {
		if named != nil && a.ID != named.ID || noAdmin && a.Admin {
			continue
		}
		c := a.LeaseCard
		if c == "" {
			c = "-"
		}
		busy = append(busy, fmt.Sprintf("%s (%s, %s)", a.Name, c, a.LeasedUntil))
	}
	return nil, nil, busy, nil
}

// audit: an administrator released it, which is a setting change and no work of the agent.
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

// An expired lease is not revived: someone else may take the name. One renewed under a minute ago is kept.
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

const (
	CleanupMerge  = "merge"
	CleanupDelete = "delete"
)

type CleanupInput struct {
	Action string
	IDs    []int64
	Into   int64
	DryRun bool
}

type CleanupItem struct {
	ID      int64
	Name    string
	Facts   AgentFacts
	Aliases []string
	Blocked []i18n.M
}

type CleanupPlan struct {
	Action string
	Into   string
	Items  []CleanupItem
}

// All or nothing. People and owner are not touched, history is not rewritten.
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
			// Otherwise the names of the aliases would become separate agents again.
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
