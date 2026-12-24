package service

import (
	"context"
	"log"

	"time"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
)

// AgentService — пул агентов: выдача свободных имён, подпись по общему токену и чистка справочника.
// Правила — internal/issue/agent.go.
type AgentService struct {
	repo  issue.AgentRepo
	users issue.UserRepo
	units issue.UserUnits
	acl   Access
	now   func() time.Time // часы хранилища: по ним истекает выдача имени
}

func NewAgentService(repo issue.AgentRepo, users issue.UserRepo, units issue.UserUnits, acl Access, now func() time.Time) *AgentService {
	return &AgentService{repo: repo, users: users, units: units, acl: acl, now: now}
}

func (s *Service) Agents() *AgentService { return s.agents }

func (s *AgentService) requireAdmin(ctx context.Context) error {
	return issue.RequireAdmin(s.acl.IsAdmin(ctx))
}

// Signer — под каким именем ляжет запись по общему токену; неизвестное имя и отключённый агент — отказ.
func (s *AgentService) Signer(ctx context.Context, name string) (string, error) {
	return issue.SignerName(ctx, s.repo, s.users, name)
}

// Touch продлевает выдачу после удавшейся записи; сбой записи не портит.
func (s *AgentService) Touch(ctx context.Context, name string) {
	if err := issue.TouchLease(ctx, s.units, s.repo, s.now(), name); err != nil && !i18n.Abandoned(ctx, err) {
		log.Printf("срок имени агента не продлён: %v", err)
	}
}

// Claim выдаёт свободное имя роли. Берёт обладатель общего токена или администратор: личный токен называет себя сам.
func (s *AgentService) Claim(ctx context.Context, in ClaimInputDTO) (*LeaseDTO, error) {
	if PrincipalOf(ctx) != nil {
		if err := s.requireAdmin(ctx); err != nil {
			return nil, err
		}
	}
	l, err := issue.ClaimAgent(ctx, s.units, s.now(), in.Role, in.Card, in.Name)
	if err != nil {
		return nil, err
	}
	return &LeaseDTO{Name: l.Name, Role: l.Role, Card: l.Card, Until: l.Until}, nil
}

// Release освобождает имя сразу; освобождение администратором попадает в журнал настроек.
func (s *AgentService) Release(ctx context.Context, name string) error {
	p := PrincipalOf(ctx)
	if p != nil {
		if err := s.requireAdmin(ctx); err != nil {
			return err
		}
	}
	return issue.ReleaseAgent(ctx, s.units, name, p != nil)
}

// List — агенты справочника со сведениями для чистки; только администратору.
func (s *AgentService) List(ctx context.Context) ([]*AgentDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	all, err := s.repo.Agents(ctx)
	if err != nil {
		return nil, err
	}
	seen, err := s.users.LastSeen(ctx)
	if err != nil {
		return nil, err
	}
	now := s.now()
	stamp := now.UTC().Format(issue.TimeLayout)
	names := map[int64]string{}
	for _, a := range all {
		names[a.ID] = a.Name
	}
	facts, err := s.repo.Facts(ctx, stamp)
	if err != nil {
		return nil, err
	}
	out := make([]*AgentDTO, 0, len(all))
	for _, a := range all {
		f := facts[a.ID]
		d := &AgentDTO{ID: a.ID, Name: a.Name, Role: a.Role, Admin: a.Admin, Disabled: a.Disabled, AliasOf: names[a.AliasOf],
			Busy: a.Busy(now), Card: a.LeaseCard, Seen: seen[a.ID], Entries: f.Entries, OpenTasks: issue.OpenTasksOf(a.ID, all, facts),
			Tokens: f.Tokens, Projects: f.Projects}
		if d.Busy {
			d.Until = a.LeasedUntil
		}
		if d.Seen != "" {
			if t, err := time.Parse(issue.TimeLayout, d.Seen); err == nil {
				d.IdleDays = int(now.Sub(t) / (24 * time.Hour))
			}
		} else {
			d.IdleDays = -1
		}
		out = append(out, d)
	}
	return out, nil
}

// RoleOf — роль агента по имени подписи (псевдоним без своей роли берёт роль основного): для отчётов по ролям.
func (s *AgentService) RoleOf(ctx context.Context) (map[string]string, error) {
	all, err := s.repo.Agents(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[int64]string{}
	for _, a := range all {
		byID[a.ID] = a.Role
	}
	out := map[string]string{}
	for _, a := range all {
		role := a.Role
		if role == "" {
			role = byID[a.AliasOf]
		}
		if role != "" {
			out[a.Name] = role
		}
	}
	return out, nil
}

func (s *AgentService) LeaseMinutes(ctx context.Context) (int, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return 0, err
	}
	return s.repo.LeaseMinutes(ctx)
}

func (s *AgentService) SetLeaseMinutes(ctx context.Context, minutes int) error {
	if err := s.requireAdmin(ctx); err != nil {
		return err
	}
	return issue.SetLeaseMinutes(ctx, s.units, minutes)
}

func (s *AgentService) SetRole(ctx context.Context, id int64, role string) error {
	if err := s.requireAdmin(ctx); err != nil {
		return err
	}
	return issue.SetAgentRole(ctx, s.units, id, role)
}

// Cleanup объединяет или удаляет агентов; DryRun — предпросмотр без изменений. lang — язык причин отказа.
func (s *AgentService) Cleanup(ctx context.Context, in CleanupInputDTO, lang string) (*CleanupDTO, error) {
	if err := s.requireAdmin(ctx); err != nil {
		return nil, err
	}
	p, err := issue.CleanupAgents(ctx, s.units, s.now(), issue.CleanupInput{Action: in.Action, IDs: in.IDs, Into: in.Into, DryRun: in.DryRun})
	if err != nil {
		return nil, err
	}
	out := &CleanupDTO{Action: p.Action, Into: p.Into, DryRun: in.DryRun, Items: make([]CleanupItemDTO, len(p.Items))}
	for i, it := range p.Items {
		blocked := []string{}
		for _, b := range it.Blocked {
			blocked = append(blocked, i18n.MsgText(lang, b.Key, b.Args))
		}
		out.Items[i] = CleanupItemDTO{ID: it.ID, Name: it.Name, Entries: it.Facts.Entries,
			OpenTasks: it.Facts.OpenTasks, Tokens: it.Facts.Tokens, Groups: it.Facts.Groups, Projects: it.Facts.Projects,
			Aliases: it.Aliases, Blocked: blocked}
	}
	return out, nil
}
