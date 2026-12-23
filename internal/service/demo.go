package service

import (
	"context"
	"log"
	"time"

	"github.com/menkar-dev/doska/internal/demo"
	"github.com/menkar-dev/doska/internal/issue"
)

// DemoDTO — состояние демо для настроек.
type DemoDTO struct {
	Installed bool   `json:"installed"`
	Project   string `json:"project,omitempty"`
}

// DemoService — демо-проект: установка, удаление и отделение его данных от общих отчётов.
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

// AutoInstall — демо в только что созданную пустую базу; в прочих ничего не добавляет. enabled false — только снимает ожидание.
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

// Install ставит демо по кнопке администратора.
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

// Remove удаляет демо целиком; confirm — число чужих карточек в нём, которые можно удалить вместе с ним.
func (s *DemoService) Remove(ctx context.Context, confirm int) error {
	if err := RequireAdmin(ctx); err != nil {
		return err
	}
	return issue.RemoveDemo(ctx, s.units, confirm, issue.AuditWho(ctx))
}

// demoScope — как демо выглядит в отчёте по project ("" — по всей доске).
type demoScope struct {
	sprints map[int64]bool // спринты демо
	hide    bool           // демо из отчёта убрать
	focus   bool           // отчёт о самом демо: чужих спринтов в нём нет
}

// general — контекст отчёта без демо, если он не о нём и на доске есть свои проекты. Доска из одного демо показывает его везде.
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

// drops — спринт не входит в этот отчёт.
func (sc demoScope) drops(sprint int64) bool {
	return sc.hide && sc.sprints[sprint] || sc.focus && !sc.sprints[sprint]
}

// Owns — project и есть установленное демо.
func (s *DemoService) Owns(ctx context.Context, project string) bool {
	st, err := s.repo.DemoState(ctx)
	return err == nil && st.State == issue.DemoInstalled && st.Project == project
}
