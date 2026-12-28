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
	AgentSessionByPrefix(ctx context.Context, prefix string) (s *AgentSession, hash string, found bool, err error)
	AgentSessionByID(ctx context.Context, id int64) (s *AgentSession, found bool, err error)
	// Names leased to the session and not expired at now.
	SessionAgents(ctx context.Context, session int64, now string) ([]*Agent, error)
	// The project of a run whose launch token works now: held by a live runner and not being stopped.
	LaunchScope(ctx context.Context, run int64, now string) (project string, live bool, err error)
}

type AgentTx interface {
	AgentRepo
	// false — занято. session 0 — not held by a session token.
	TakeLease(ctx context.Context, id int64, now, until, card string, session int64) (bool, error)
	// false — another live session holds the name.
	BindLease(ctx context.Context, id, session int64, now, until string) (bool, error)
	ExtendSessionLease(ctx context.Context, session, id int64, now, until string) error
	InsertAgentSession(ctx context.Context, s AgentSession, hash string) (int64, error)
	RenewAgentSession(ctx context.Context, id int64, expires string) error
	// Also returns the names of the session.
	RevokeAgentSession(ctx context.Context, id int64, at string) error
	RevokeAgentSessionsExcept(ctx context.Context, gen, at string) (int64, error)
	PruneAgentSessions(ctx context.Context, before string) error
	RevokeRunSessions(ctx context.Context, run int64, at string) error
	ExtendLease(ctx context.Context, id int64, now, until string) error
	DropLease(ctx context.Context, id int64) error
	PutRole(ctx context.Context, id int64, role string) error
	PutLeaseMinutes(ctx context.Context, minutes int) error
	// Псевдонимы делаемого агента переходят к main; его роли, группы и выдача снимаются.
	MakeAlias(ctx context.Context, id, main int64) error
	// Имя в истории остаётся текстом.
	DeleteAgent(ctx context.Context, id int64) error
}
