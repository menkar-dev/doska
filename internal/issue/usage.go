package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Usage statistics. Counter names are a closed list, so no text of a user can reach the table.

type UsageAudience string

const (
	UsagePeople UsageAudience = "people"
	UsageAgents UsageAudience = "agents"
)

const (
	UsageRetentionDays = 180
	// limits of one batch from a browser
	UsageBatchNames  = 20
	UsageBatchAmount = 100
)

const (
	UsageJQL         = "use.jql"
	UsageSearchEmpty = "search.empty"
	UsageErrorPage   = "error.page"
	UsageAPIRead     = "api.read"
	UsageAPIWrite    = "api.write"
	UsageMCPCall     = "mcp.call"
	UsageAPIJQL      = "api.jql"
	UsageAPIEmpty    = "api.empty"
)

var (
	UsageScreens = []string{"screen.board", "screen.backlog", "screen.issue", "screen.search", "screen.sprints",
		"screen.plan", "screen.sprint", "screen.releases", "screen.reports", "screen.dashboard", "screen.status",
		"screen.inbox", "screen.activity", "screen.roadmap", "screen.settings", "screen.account"}
	// what only the browser sees; the only names it may send
	UsageBrowser = []string{"use.quick_filter", "use.filters_popup", "use.group.none", "use.group.epic",
		"use.group.assignee", "use.group.status", "use.group.priority", "use.group.type", "use.group.release", "use.group.project", "use.group.field", "use.fold_all", "form.issue.dropped", "error.shown"}
	UsageServer     = []string{UsageJQL, UsageSearchEmpty, UsageErrorPage}
	UsageAgentNames = []string{UsageAPIRead, UsageAPIWrite, UsageMCPCall, UsageAPIJQL, UsageAPIEmpty}
)

type UsageRow struct {
	Day      string
	Name     string
	Audience UsageAudience
	N        int64
}

type UsageTotal struct {
	Name     string
	Audience UsageAudience
	Week     int64
	Month    int64
}

type UsageRepo interface {
	UsageEnabled(ctx context.Context) (bool, error)
	// both write the audit entry in the same transaction
	SetUsageEnabled(ctx context.Context, on bool, author string, ev i18n.M) error
	// adds to the rows that are there, so several processes may write one row
	AddUsage(ctx context.Context, rows []UsageRow) error
	UsageTotals(ctx context.Context, weekFrom, monthFrom string) ([]UsageTotal, error)
	DeleteUsageBefore(ctx context.Context, day string) error
	DeleteUsage(ctx context.Context, author string, ev i18n.M) error
}

func SwitchUsage(ctx context.Context, r UsageRepo, on bool) error {
	ev := Ev("au.usage_off")
	if on {
		ev = Ev("au.usage_on")
	}
	return r.SetUsageEnabled(ctx, on, AuditWho(ctx), ev)
}

func ForgetUsage(ctx context.Context, r UsageRepo) error {
	return r.DeleteUsage(ctx, AuditWho(ctx), Ev("au.usage_deleted"))
}
