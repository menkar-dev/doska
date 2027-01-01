package service

import (
	"context"
	"log"
	"time"

	"github.com/menkar-dev/doska/internal/demo"
	"github.com/menkar-dev/doska/internal/issue"
)

type DemoDTO struct {
	Installed bool   `json:"installed"`
	Project   string `json:"project,omitempty"`
}

type DemoService struct {
	repo  issue.DemoRepo
	units issue.AdminRepo
	now   func() time.Time
}

func NewDemoService(repo issue.DemoRepo, units issue.AdminRepo, now func() time.Time) *DemoService {
	return &DemoService{repo: repo, units: units, now: now}
}

func (s *Service) Demo() *DemoService { return s.demo }

func (s *DemoService) State(ctx context.Context) (DemoDTO, error) {
	if err := RequireAdmin(ctx); err != nil {
		return DemoDTO{}, err
	}
	st, err := s.repo.DemoState(ctx)
	if err != nil || st.State != issue.DemoInstalled {
		return DemoDTO{}, err
	}
	return DemoDTO{Installed: true, Project: st.Project}, nil
}

// Installs only into a new empty database; with enabled false it just stops waiting.
func (s *DemoService) AutoInstall(ctx context.Context, enabled bool) error {
	st, err := s.repo.DemoState(ctx)
	if err != nil || st.State != issue.DemoPending {
		return err
	}
	var set *demo.Set
	if enabled {
		if set, err = demo.Build(s.now()); err != nil {
			return err
		}
	}
	st, err = s.repo.InstallDemo(ctx, set, "taskboard", true)
	if err == nil && st.State == issue.DemoInstalled {
		log.Printf("создан демо-проект %s; удалить — Настройки → Рабочее пространство", st.Project)
	}
	return err
}

func (s *DemoService) Install(ctx context.Context) (DemoDTO, error) {
	if err := RequireAdmin(ctx); err != nil {
		return DemoDTO{}, err
	}
	set, err := demo.Build(s.now())
	if err != nil {
		return DemoDTO{}, err
	}
	st, err := s.repo.InstallDemo(ctx, set, issue.AuditWho(ctx), false)
	if err != nil {
		return DemoDTO{}, err
	}
	return DemoDTO{Installed: true, Project: st.Project}, nil
}

// confirm is the number of others' cards that may be deleted along with the demo.
func (s *DemoService) Remove(ctx context.Context, confirm int) error {
	if err := RequireAdmin(ctx); err != nil {
		return err
	}
	return issue.RemoveDemo(ctx, s.units, confirm, issue.AuditWho(ctx))
}

type demoScope struct {
	sprints map[int64]bool // demo sprints
	hide    bool           // leave the demo out of the report
	focus   bool           // the sprint holds nothing but the demo
}

// A board that holds only the demo shows it everywhere.
func (s *DemoService) general(ctx context.Context, project string) (context.Context, demoScope, error) {
	var sc demoScope
	if s == nil {
		return ctx, sc, nil
	}
	st, err := s.repo.DemoState(ctx)
	if err != nil || st.State != issue.DemoInstalled {
		return ctx, sc, err
	}
	sc.sprints = map[int64]bool{}
	for _, id := range st.Sprints {
		sc.sprints[id] = true
	}
	others, err := s.repo.HasOtherProjects(ctx, st.Project)
	if err != nil || !others {
		return ctx, sc, err
	}
	if project == st.Project {
		sc.focus = true
		return ctx, sc, nil
	}
	sc.hide = true
	return issue.HideProject(ctx, st.Project), sc, nil
}

func (sc demoScope) drops(sprint int64) bool {
	return sc.hide && sc.sprints[sprint] || sc.focus && !sc.sprints[sprint]
}

func (s *DemoService) Owns(ctx context.Context, project string) bool {
	st, err := s.repo.DemoState(ctx)
	return err == nil && st.State == issue.DemoInstalled && st.Project == project
}
