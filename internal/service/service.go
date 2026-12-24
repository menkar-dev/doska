// Package service — вход адаптеров (web, mcp, view): запись и чтения доски. Наружу уходит DTO,
// внутри — модель от репозиториев store и правила internal/issue (docs/service-layer.md).
package service

import (
	"context"
	"time"

	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/store"
)

// Service — единственная точка записи для REST, UI и MCP.
type Service struct {
	demo          *DemoService
	st            *store.Store
	workflows     *WorkflowService
	versions      *VersionService
	filters       *FilterService
	labels        *LabelService
	projects      *ProjectService
	sprints       *SprintService
	users         *UserService
	agents        *AgentService
	runs          *RunService
	auth          *AuthService
	tokens        *TokenService
	permissions   *PermissionService
	audit         *AuditService
	tasks         *TaskService
	comments      *CommentService
	worklogs      *WorklogService
	links         *LinkService
	attachments   *AttachmentService
	notifications *NotificationService
	reports       *ReportService
	suggest       *jql.Suggester
}

// New — точка сборки доменных сервисов над портами хранилища.
func New(st *store.Store) *Service {
	acl := principalAccess{}
	hasher := st.Hasher()
	tasks := NewTaskService(st.TaskRepo(), st.TaskUnits(), st.WorkflowRepo(), st.WorklogRepo(), st, st.SprintRepo(), acl)
	versions := NewVersionService(st.VersionRepo(), st.AdminRepo(), st.AdminRepo().Reads(), st, acl, st.Today)
	sprints := NewSprintService(st.SprintRepo(), st.SprintUnits(), tasks.Planning(st.PlanReads()), tasks, acl, st.Today)
	projects := NewProjectService(st.ProjectRepo(), st.AdminRepo(), acl)
	demos := NewDemoService(st.DemoRepo(), st.AdminRepo(), func() time.Time { return st.Now() })
	reports := NewReportService(st.ReportRepo(), st.Statuses(), tasks, sprints, projects, versions, func() time.Time { return st.Now() })
	comments := NewCommentService(st.EntryRepo(), st.CommentUnits(), st.TaskRepo(), st.ProjectRepo(), st, acl)
	reports.demo, comments.demo = demos, demos
	return &Service{st: st, demo: demos,
		workflows:     NewWorkflowService(st.WorkflowRepo(), st.AdminRepo(), acl),
		versions:      versions,
		filters:       NewFilterService(st.FilterRepo(), st.AdminRepo(), acl, st),
		labels:        NewLabelService(st.LabelRepo(), st.AdminRepo(), acl),
		projects:      projects,
		sprints:       sprints,
		users:         NewUserService(st.UserRepo(), st.UserUnits(), hasher, st.ProjectRepo(), acl),
		agents:        NewAgentService(st.AgentRepo(), st.UserRepo(), st.UserUnits(), acl, func() time.Time { return st.Now() }),
		runs:          NewRunService(st.RunRepo(), st.UserUnits(), st.UserRepo(), st.SessionRepo(), st.AgentRepo(), st.ProjectRepo(), tasks, acl, func() time.Time { return st.Now() }),
		auth:          NewAuthService(st.UserRepo(), st.SessionRepo(), st.UserUnits(), hasher, st.PermissionRepo()),
		tokens:        NewTokenService(st.UserRepo(), st.TokenRepo(), st.UserUnits()),
		permissions:   NewPermissionService(st.PermissionRepo(), st.PermissionUnits(), st.UserRepo(), acl),
		audit:         NewAuditService(st.AuditRepo(), acl),
		tasks:         tasks,
		comments:      comments,
		worklogs:      NewWorklogService(st.WorklogRepo(), st.WorklogUnits(), st.TaskRepo(), acl, st.Today),
		links:         NewLinkService(st.LinkUnits(), st.TaskRepo(), acl),
		attachments:   NewAttachmentService(st.AttachRepo(), st.AttachUnits(), st.AttachFiles(), st.TaskRepo(), acl),
		notifications: NewNotificationService(st.NotificationRepo(), st.NotificationUnits(), st.TaskRepo(), st, acl),
		suggest:       jql.NewSuggester(st.SuggestRepo(), tasks),
		reports:       reports,
	}
}

func (s *Service) Tasks() *TaskService { return s.tasks }

func (s *Service) Resolve(ctx context.Context, ref string) (int64, error) {
	return s.tasks.Resolve(ctx, ref)
}

func (s *Service) Ref(ctx context.Context, v any) (int64, error) { return s.tasks.ResolveAny(ctx, v) }

// RefRequired — как Ref, но пустая ссылка отказ empty: текст отказа у каждого канала свой.
func (s *Service) RefRequired(ctx context.Context, v any, empty func() error) (int64, error) {
	id, err := s.tasks.ResolveAny(ctx, v)
	if err == nil && id == 0 {
		err = empty()
	}
	return id, err
}
