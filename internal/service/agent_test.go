package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/menkar-dev/doska/internal/issue"
)

// countingAgents — фейк хранения, считающий обращения; лишний вызов не из списка уронит тест паникой.
type countingAgents struct {
	issue.AgentRepo
	issue.UserRepo
	n     int
	calls int
}

func (c *countingAgents) Agents(context.Context) ([]*issue.Agent, error) {
	c.calls++
	out := make([]*issue.Agent, c.n)
	for i := range out {
		out[i] = &issue.Agent{ID: int64(i + 1), Name: fmt.Sprintf("bot-%d", i)}
	}
	return out, nil
}

func (c *countingAgents) Facts(context.Context, string) (map[int64]issue.AgentFacts, error) {
	c.calls++
	return nil, nil
}

func (c *countingAgents) LastSeen(context.Context) (map[int64]string, error) {
	c.calls++
	return nil, nil
}

type anyAdmin struct{ Access }

func (anyAdmin) IsAdmin(context.Context) bool { return true }

// Список агентов читается постоянным числом запросов, сколько бы их ни было.
func TestAgentListQueriesDoNotGrow(t *testing.T) {
	for _, n := range []int{1, 200} {
		repo := &countingAgents{n: n}
		s := NewAgentService(repo, repo, nil, anyAdmin{}, time.Now)
		out, err := s.List(context.Background())
		if err != nil || len(out) != n || repo.calls != 3 {
			t.Fatalf("агентов %d: получено %d, обращений %d, %v", n, len(out), repo.calls, err)
		}
	}
}
