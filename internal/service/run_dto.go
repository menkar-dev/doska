package service

import (
	"fmt"
	"strings"

	"github.com/menkar-dev/doska/internal/issue"
)

type RunDTO struct {
	ID        int64  `json:"id"`
	Agent     string `json:"agent"`
	Role      string `json:"role"`
	State     string `json:"state"`
	NoteCode  string `json:"note_code,omitempty"`
	Note      string `json:"note,omitempty"`
	StartedBy string `json:"started_by"`
	StoppedBy string `json:"stopped_by,omitempty"`
	CreatedAt string `json:"created_at"`
	ClaimedAt string `json:"claimed_at,omitempty"`
	RunningAt string `json:"running_at,omitempty"`
	EndedAt   string `json:"ended_at,omitempty"`
}

func (d *RunDTO) Who() string {
	if d.Agent != "" {
		return d.Agent
	}
	return d.Role
}

func (d *RunDTO) Active() bool {
	switch d.State {
	case issue.RunQueued, issue.RunClaimed, issue.RunRunning, issue.RunStopping:
		return true
	}
	return false
}

func (d *RunDTO) CanStop() bool {
	return d.Active() && d.State != issue.RunStopping || d.State == issue.RunLost
}

func (d *RunDTO) CanRetry() bool {
	return d.State == issue.RunFailed || d.State == issue.RunStopped || d.State == issue.RunLost
}

func runDTO(r *issue.Run) *RunDTO {
	d := &RunDTO{ID: r.ID, Agent: r.Agent, Role: r.Role, State: r.State, StartedBy: r.StartedBy, StoppedBy: r.StoppedBy,
		CreatedAt: r.CreatedAt, ClaimedAt: r.ClaimedAt, RunningAt: r.RunningAt, EndedAt: r.EndedAt}
	if code, ok := strings.CutPrefix(r.Note, issue.RunNotePrefix); ok {
		d.NoteCode = code
	} else {
		d.Note = r.Note
	}
	return d
}

type RunnerRunDTO struct {
	ID      int64  `json:"id"`
	Issue   string `json:"issue"`
	Project string `json:"project"`
	Agent   string `json:"agent"`
	Role    string `json:"role"`
	State   string `json:"state"`
	Mine    bool   `json:"mine"`
	// Seconds left rather than a timestamp: the runner's clock may be wrong.
	LeaseLeft int `json:"lease_left_seconds"`
}

type IssueRunsDTO struct {
	Enabled   bool      `json:"enabled"`
	CanLaunch bool      `json:"can_launch"`
	Refusal   string    `json:"refusal,omitempty"`
	Runners   int       `json:"runners"`
	Connected int       `json:"connected"`
	Full      bool      `json:"full"`
	Runs      []*RunDTO `json:"runs"`
	Agents    []string  `json:"agents,omitempty"`
	Roles     []string  `json:"roles,omitempty"`
}

func (d *IssueRunsDTO) Last() *RunDTO {
	if len(d.Runs) == 0 {
		return nil
	}
	return d.Runs[0]
}

func (d *IssueRunsDTO) Waiting() string {
	l := d.Last()
	queued := l != nil && l.State == issue.RunQueued
	switch {
	case !d.Enabled || !queued && (d.Active() || !d.CanLaunch):
		return ""
	case d.Runners == 0:
		return "none"
	case d.Connected == 0:
		return "offline"
	case !queued || l.NoteCode != "" || l.Note != "":
		return ""
	case d.Full:
		return "limit"
	}
	return "soon"
}

func (d *IssueRunsDTO) Seen() string {
	l := d.Last()
	if l == nil {
		return ""
	}
	return fmt.Sprintf("%d|%s|%s|%s|%d", l.ID, l.State, l.NoteCode, l.Note, d.Connected)
}

func (d *IssueRunsDTO) Earlier() []*RunDTO {
	if len(d.Runs) < 2 {
		return nil
	}
	return d.Runs[1:]
}

func (d *IssueRunsDTO) Active() bool { l := d.Last(); return l != nil && l.Active() }

func (d *IssueRunsDTO) IsAgent(name string) bool {
	for _, a := range d.Agents {
		if a == name {
			return true
		}
	}
	return false
}

type RunnerDTO struct {
	ID         int64    `json:"id"`
	Name       string   `json:"name"`
	Prefix     string   `json:"prefix"`
	Projects   []string `json:"projects"`
	CreatedBy  string   `json:"created_by"`
	CreatedAt  string   `json:"created_at"`
	LastSeenAt string   `json:"last_seen_at,omitempty"`
	Connected  bool     `json:"connected"`
	Here       bool     `json:"here"`
}

type IssuedRunnerDTO struct {
	RunnerDTO
	Token string `json:"token"`
}

const (
	RefusalPassword = "password"
	RefusalAllow    = "allow"
)

type LauncherDTO struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Allowed  bool   `json:"allowed"`
}

func (d *LaunchSettingsDTO) Seen() string {
	var b strings.Builder
	for _, r := range d.Runners {
		fmt.Fprintf(&b, "%d|%t|%s;", r.ID, r.Connected, strings.Join(r.Projects, ","))
	}
	return b.String()
}

type LaunchSettingsDTO struct {
	Enabled    bool          `json:"enabled"`
	Limit      int           `json:"limit"`
	MaxLimit   int           `json:"max_limit"`
	Refusal    string        `json:"refusal,omitempty"`
	CanChange  bool          `json:"can_change"`
	Runners    []*RunnerDTO  `json:"runners"`
	People     []LauncherDTO `json:"people"`
	CanAllow   bool          `json:"can_allow"`
	RestoredAt string        `json:"restored_at,omitempty"`
}

// The secret goes only to the runner that holds the run; the title names the commit of the agent's work.
type LaunchTokenDTO struct {
	Token   string `json:"token"`
	Name    string `json:"name"`
	Title   string `json:"title"`
	Expires string `json:"expires_at"`
}
