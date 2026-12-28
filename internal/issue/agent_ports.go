package issue

import "context"

type AgentRepo interface {
	Agents(ctx context.Context) ([]*Agent, error)
	AgentByName(ctx context.Context, name string) (a *Agent, found bool, err error)
	AgentByID(ctx context.Context, id int64) (a *Agent, found bool, err error)
	// Давно свободные первыми.
	Pool(ctx context.Context, role string) ([]*Agent, error)
	// Кого нет в ответе, у того пусто.
	Facts(ctx context.Context, now string) (map[int64]AgentFacts, error)
	LeaseMinutes(ctx context.Context) (int, error)
}

type AgentTx interface {
	AgentRepo
	// false — занято.
	TakeLease(ctx context.Context, id int64, now, until, card string) (bool, error)
	ExtendLease(ctx context.Context, id int64, now, until string) error
	DropLease(ctx context.Context, id int64) error
	PutRole(ctx context.Context, id int64, role string) error
	PutLeaseMinutes(ctx context.Context, minutes int) error
	// Псевдонимы делаемого агента переходят к main; его роли, группы и выдача снимаются.
	MakeAlias(ctx context.Context, id, main int64) error
	// Имя в истории остаётся текстом.
	DeleteAgent(ctx context.Context, id int64) error
}
