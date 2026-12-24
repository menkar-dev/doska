package issue

import "context"

// AgentRepo — порт хранения пула агентов: строки users вида agent с их agent_profiles.
type AgentRepo interface {
	// Agents — все агенты по имени.
	Agents(ctx context.Context) ([]*Agent, error)
	AgentByName(ctx context.Context, name string) (a *Agent, found bool, err error)
	AgentByID(ctx context.Context, id int64) (a *Agent, found bool, err error)
	// Pool — агенты роли, которых можно выдать (не отключённые, не псевдонимы): давно свободные первыми.
	Pool(ctx context.Context, role string) ([]*Agent, error)
	// Facts — что завязано на агентах, по номеру; кого нет в ответе, у того пусто.
	Facts(ctx context.Context, now string) (map[int64]AgentFacts, error)
	// LeaseMinutes — настройка срока выдачи; не задана — DefaultLeaseMinutes.
	LeaseMinutes(ctx context.Context) (int, error)
}

// AgentTx — репозиторий над единицей работы.
type AgentTx interface {
	AgentRepo
	// TakeLease выдаёт имя, только если оно свободно на now; false — занято.
	TakeLease(ctx context.Context, id int64, now, until, card string) (bool, error)
	// ExtendLease продлевает только действующую на now выдачу.
	ExtendLease(ctx context.Context, id int64, now, until string) error
	DropLease(ctx context.Context, id int64) error
	PutRole(ctx context.Context, id int64, role string) error
	PutLeaseMinutes(ctx context.Context, minutes int) error
	// MakeAlias делает агента псевдонимом main: его псевдонимы переходят к main, роли в проектах, группы и выдача
	// снимаются.
	MakeAlias(ctx context.Context, id, main int64) error
	// DeleteAgent стирает строку агента с ролями и токенами; имя в истории остаётся текстом.
	DeleteAgent(ctx context.Context, id int64) error
}
