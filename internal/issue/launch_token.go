package issue

import (
	"context"
	"fmt"
	"time"

	"github.com/menkar-dev/doska/internal/i18n"
)

// A launch token is a session token bound to one run. Whether it works is decided by the run at every use; the
// store also revokes it for good when the run stops or ends.

// longer than any launch may work; the run decides the real end
const launchTokenMax = 8 * 24 * time.Hour

// A new token replaces the previous one of the run, so a lost answer leaves nothing extra behind.
func IssueLaunchToken(ctx context.Context, units UserUnits, now time.Time, gen string, runner *Runner, id int64, claim string) (*IssuedAgentSession, int64, error) {
	if gen == "" {
		return nil, 0, i18n.Conflict("err.runs.no_token_secret")
	}
	prefix, err := randHex(tokenPrefix)
	if err != nil {
		return nil, 0, err
	}
	secret, err := randHex(tokenSecret)
	if err != nil {
		return nil, 0, err
	}
	stamp := stampOf(now)
	var out *IssuedAgentSession
	var task int64
	err = units.Write(ctx, func(u UserUnit) error {
		r, err := heldRun(ctx, u.RunTx(), runner, id, claim)
		if err != nil {
			return err
		}
		if r.State != RunClaimed && r.State != RunRunning {
			return i18n.Conflict("err.runs.ended")
		}
		at := u.AgentTx()
		a, err := mainAgent(ctx, at, r.Agent)
		if err != nil {
			return err
		}
		if a == nil || a.Admin {
			return i18n.Conflict("err.runs.token_agent", r.Agent)
		}
		rights, err := RightsFor(ctx, u.Rights(), a.ID)
		if err != nil {
			return err
		}
		if !rights.Can(PermBrowse, r.Project) {
			return i18n.Conflict("err.runs.token_no_role", r.Agent, r.Project)
		}
		if err := at.PruneAgentSessions(ctx, now.Add(-agentSessionKeep).UTC().Format(TimeLayout)); err != nil {
			return err
		}
		if err := at.RevokeRunSessions(ctx, id, stamp); err != nil {
			return err
		}
		expires := stampOf(now.Add(launchTokenMax))
		if _, err := at.InsertAgentSession(ctx, AgentSession{UserID: a.ID, Run: id, Prefix: prefix, SecretGen: gen,
			CreatedAt: stamp, ExpiresAt: expires, MaxExpiresAt: expires}, hashSecret(secret)); err != nil {
			return err
		}
		task = r.Task
		out = &IssuedAgentSession{Token: AgentTokenScheme + prefix + "_" + secret, Name: a.Name, Role: a.Role, Expires: expires}
		return u.Audit(ctx, "runner:"+runner.Name, fmt.Sprintf("user:%d", a.ID), Ev("au.agent_token_issued", a.Name, a.Role, prefix))
	})
	return out, task, err
}

func authenticateLaunch(ctx context.Context, agents AgentRepo, users UserRepo, s *AgentSession, stamp string) (*AgentSessionAuth, bool) {
	project, live, err := agents.LaunchScope(ctx, s.Run, stamp)
	if err != nil || !live {
		return nil, false
	}
	u, found, err := users.UserByID(ctx, s.UserID)
	if err != nil || !found || u.Disabled || u.Kind != KindAgent || u.IsAdmin() {
		return nil, false
	}
	return &AgentSessionAuth{ID: s.ID, Expires: s.ExpiresAt, MaxExpires: s.MaxExpiresAt, Primary: u, Names: []*User{u},
		Launch: true, Project: project}, true
}

// OnlyProject narrows a principal to one project: no administration, nothing seen or written elsewhere.
func (p *Principal) OnlyProject(project string) *Principal {
	out := &Principal{UserID: p.UserID, Name: p.Name, Author: p.Author, Rights: &Rights{perms: map[string]map[string]bool{}}}
	if r := p.Rights; r != nil {
		out.Rights.disabled, out.Rights.projects = r.disabled, r.projects
		if perms := r.perms[project]; perms != nil {
			out.Rights.perms[project] = perms
		}
	}
	return out
}
