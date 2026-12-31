// Package service — вход адаптеров (docs/service-layer.md).
package service

import (
	"context"
	"log"
	"time"

	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/store"
)

type Service struct {
	demo          *DemoService
	imports       *ImportService
	st            *store.Store
	workflows     *WorkflowService
	versions      *VersionService
	filters       *FilterService
	quick         *QuickService
	git           *GitService
	labels        *LabelService
	projects      *ProjectService
	sprints       *SprintService
	users         *UserService
	agents        *AgentService
	runs          *RunService
	auth          *AuthService
	second        *SecondStepService
	tokens        *TokenService
	permissions   *PermissionService
	audit         *AuditService
	extensions    *ExtensionService
	tasks         *TaskService
	usage         *UsageService
	comments      *CommentService
	worklogs      *WorklogService
	links         *LinkService
	attachments   *AttachmentService
	notifications *NotificationService
	reports       *ReportService
	suggest       *jql.Suggester
	fields        *FieldService
	types         *TypeService
}

type Option func(*options)

type options struct{ extensionsOff bool }

// WithoutExtensions is the start flag: no package is read, compiled or run until the next start without it.
func WithoutExtensions() Option { return func(o *options) { o.extensionsOff = true } }

func New(st *store.Store, opts ...Option) *Service {
	var o options
	for _, f := range opts {
		f(&o)
	}
	acl := principalAccess{}
	hasher := st.Hasher()
	tasks := NewTaskService(st.TaskRepo(), st.TaskUnits(), st.WorkflowRepo(), st.WorklogRepo(), st, st.SprintRepo(), st.GitRepo(), acl)
	tasks.now = func() time.Time { return st.Now() }
	versions := NewVersionService(st.VersionRepo(), st.AdminRepo(), st.AdminRepo().Reads(), st, acl, st.Today)
	sprints := NewSprintService(st.SprintRepo(), st.SprintUnits(), tasks.Planning(st.PlanReads()), tasks, acl, st.Today)
	projects := NewProjectService(st.ProjectRepo(), st.AdminRepo(), acl)
	fields := NewFieldService(st.ValueReads(), st, st.AdminRepo(), projects, acl)
	tasks.fields = fields
	demos := NewDemoService(st.DemoRepo(), st.AdminRepo(), func() time.Time { return st.Now() })
	reports := NewReportService(st.ReportRepo(), st.Statuses(), tasks, sprints, projects, versions, func() time.Time { return st.Now() })
	comments := NewCommentService(st.EntryRepo(), st.CommentUnits(), st.TaskRepo(), st.ProjectRepo(), st, acl)
	reports.demo, comments.demo = demos, demos
	reports.types = st
	git := NewGitService(st.GitRepo(), st.ProjectRepo(), st.AdminRepo(), st.UserRepo(), acl, func() time.Time { return st.Now() })
	tasks.pullURL = git.pullURL
	workflows, labels := NewWorkflowService(st.WorkflowRepo(), st.AdminRepo(), acl), NewLabelService(st.LabelRepo(), st.AdminRepo(), acl)
	extensions := NewExtensionService(st.ExtensionRepo(), st.ExtensionUnits(), workflows, labels, st.Stamp)
	extensions.disabled = o.extensionsOff
	extensions.types = st.Types
	extensions.trials, extensions.resolve = st.ExtensionTrials(), tasks.Resolve
	extensions.answers.repo, extensions.registry.Answered = st.ExtensionAnswers(), extensions.answers.add
	projects.extended = extensions.usedIn
	st.SetRules(extensions.Rules())
	if err := extensions.Load(context.Background()); err != nil {
		log.Printf("extensions: %v", err)
	}
	return &Service{extensions: extensions, st: st, demo: demos, imports: NewImportService(st.ImportReads(), st.AdminRepo()),
		workflows:     workflows,
		versions:      versions,
		filters:       NewFilterService(st.FilterRepo(), st.AdminRepo(), acl, st),
		git:           git,
		quick:         NewQuickService(st.QuickRepo(), st.ProjectRepo(), st.AdminRepo(), acl),
		labels:        labels,
		projects:      projects,
		sprints:       sprints,
		users:         NewUserService(st.UserRepo(), st.UserUnits(), hasher, st.ProjectRepo(), acl),
		agents:        NewAgentService(st.AgentRepo(), st.UserRepo(), st.UserUnits(), acl, func() time.Time { return st.Now() }),
		runs:          NewRunService(st.RunRepo(), st.UserUnits(), st.UserRepo(), st.SessionRepo(), st.AgentRepo(), st.ProjectRepo(), tasks, acl, func() time.Time { return st.Now() }),
		auth:          NewAuthService(st.UserRepo(), st.SessionRepo(), st.UserUnits(), hasher, st.PermissionRepo()),
		second:        NewSecondStepService(st.SecondStepRepo(), st.UserRepo(), st.SessionRepo(), st.UserUnits(), hasher, acl, func() time.Time { return st.Now() }),
		tokens:        NewTokenService(st.UserRepo(), st.TokenRepo(), st.UserUnits()),
		permissions:   NewPermissionService(st.PermissionRepo(), st.PermissionUnits(), st.UserRepo(), acl),
		audit:         NewAuditService(st.AuditRepo(), acl),
		tasks:         tasks,
		usage:         NewUsageService(st.UsageRepo(), acl, func() time.Time { return st.Now() }),
		comments:      comments,
		worklogs:      NewWorklogService(st.WorklogRepo(), st.WorklogUnits(), st.TaskRepo(), acl, st.Today),
		links:         NewLinkService(st.LinkUnits(), st.TaskRepo(), acl),
		attachments:   NewAttachmentService(st.AttachRepo(), st.AttachUnits(), st.AttachFiles(), st.TaskRepo(), acl),
		notifications: NewNotificationService(st.NotificationRepo(), st.NotificationUnits(), st.TaskRepo(), st, acl),
		suggest:       jql.NewSuggester(st.SuggestRepo(), tasks),
		reports:       reports,
		fields:        fields,
		types:         NewTypeService(st, st.AdminRepo(), projects, acl),
	}
}

func (s *Service) Tasks() *TaskService { return s.tasks }

func (s *Service) Extensions() *ExtensionService { return s.extensions }

func (s *Service) Resolve(ctx context.Context, ref string) (int64, error) {
	return s.tasks.Resolve(ctx, ref)
}

func (s *Service) Ref(ctx context.Context, v any) (int64, error) { return s.tasks.ResolveAny(ctx, v) }

// пустая ссылка — отказ empty: его текст у каждого канала свой
func (s *Service) RefRequired(ctx context.Context, v any, empty func() error) (int64, error) {
	id, err := s.tasks.ResolveAny(ctx, v)
	if err == nil && id == 0 {
		err = empty()
	}
	return id, err
}

func (s *Service) Usage() *UsageService { return s.usage }
