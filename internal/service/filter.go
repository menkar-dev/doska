package service

import (
	"context"
	"log"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/issue"
)

// FilterCounter — сколько задач находит каждый фильтр. Запуск JQL по задачам — поиск, а не хранение фильтра:
// он остаётся в хранилище до переноса домена задач.
type FilterCounter interface {
	FilterCounts(ctx context.Context, fs []*issue.SavedFilter, archivedProjects bool) map[int64]int
	// StoredFilters — все фильтры без проверки видимости: Counts получает уже отобранные List.
	StoredFilters(ctx context.Context) ([]*issue.SavedFilter, error)
}

// FilterService — сценарии сохранённых фильтров над портами.
type FilterService struct {
	repo   issue.FilterRepo // чтения вне транзакции
	units  issue.AdminRepo  // граница транзакции записей
	acl    Access
	counts FilterCounter
}

func NewFilterService(repo issue.FilterRepo, units issue.AdminRepo, acl Access, counts FilterCounter) *FilterService {
	return &FilterService{repo: repo, units: units, acl: acl, counts: counts}
}

func (s *Service) Filters() *FilterService { return s.filters }

// List — все фильтры по имени.
func (s *FilterService) List(ctx context.Context) ([]FilterDTO, error) {
	fs, err := s.repo.Filters(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]FilterDTO, len(fs))
	for i, f := range fs {
		out[i] = *s.dto(ctx, f)
	}
	return out, nil
}

// Get — фильтр по номеру или имени (без учёта регистра).
func (s *FilterService) Get(ctx context.Context, ref string) (*FilterDTO, error) {
	f, err := issue.LoadFilter(ctx, s.repo, ref)
	if err != nil {
		return nil, err
	}
	return s.dto(ctx, f), nil
}

// dto — фильтр наружу: статусы в запросе названы текущими ключами.
func (s *FilterService) dto(ctx context.Context, f *issue.SavedFilter) *FilterDTO {
	shown := *f
	shown.JQL = s.repo.ShowJQL(ctx, f.JQL)
	return FilterOf(&shown)
}

// Resolve — модель фильтра по номеру или имени для запуска поиска; пустая ссылка — nil (искать по своему запросу).
func (s *FilterService) Resolve(ctx context.Context, ref string) (*issue.SavedFilter, error) {
	if strings.TrimSpace(ref) == "" {
		return nil, nil
	}
	return issue.LoadFilter(ctx, s.repo, ref)
}

// Counts — сколько задач находит каждый фильтр; не выполнившийся в карту не попадает.
func (s *FilterService) Counts(ctx context.Context, fs []FilterDTO, archivedProjects bool) map[int64]int {
	// Считаем по хранимому запросу, как и выдача фильтра: в DTO он показан ключами. Видимость fs уже проверил
	// List — второй разбор каждого запроса ради неё не нужен.
	all, err := s.counts.StoredFilters(ctx)
	if err != nil {
		log.Printf("счётчики фильтров: %v", err)
		return map[int64]int{}
	}
	byID := make(map[int64]*issue.SavedFilter, len(all))
	for _, m := range all {
		byID[m.ID] = m
	}
	ms := make([]*issue.SavedFilter, 0, len(fs))
	for _, f := range fs {
		if m := byID[f.ID]; m != nil {
			ms = append(ms, m)
		}
	}
	return s.counts.FilterCounts(ctx, ms, archivedProjects)
}

// Create — новый фильтр; наружу — перечитанный.
func (s *FilterService) Create(ctx context.Context, in FilterInputDTO) (*FilterDTO, error) {
	id, err := issue.CreateFilter(ctx, s.units, in.model())
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, strconv.FormatInt(id, 10))
}

// Update — правка имени и запроса; чужой фильтр правит только администратор в интерфейсе.
func (s *FilterService) Update(ctx context.Context, id int64, in FilterInputDTO) (*FilterDTO, error) {
	if err := issue.UpdateFilter(ctx, s.units, id, in.model(), s.acl.CanAnyAuthor(ctx)); err != nil {
		return nil, err
	}
	return s.Get(ctx, strconv.FormatInt(id, 10))
}

// Save — запрос под именем: есть такой фильтр — запрос заменяется, нет — создаётся.
func (s *FilterService) Save(ctx context.Context, name, jql, author string) (*FilterDTO, error) {
	cur, found, err := issue.FilterNamed(ctx, s.repo, name)
	if err != nil {
		return nil, err
	}
	if found {
		return s.Update(ctx, cur.ID, FilterInputDTO{JQL: &jql, Author: author})
	}
	return s.Create(ctx, FilterInputDTO{Name: &name, JQL: &jql, Author: author})
}

// Delete — удаление по номеру; чужой фильтр удаляет только администратор в интерфейсе.
func (s *FilterService) Delete(ctx context.Context, id int64, author string) error {
	return issue.DeleteFilter(ctx, s.units, id, author, s.acl.CanAnyAuthor(ctx))
}

// DeleteByRef — удаление по номеру или имени; наружу — удалённый фильтр.
func (s *FilterService) DeleteByRef(ctx context.Context, ref, author string) (*FilterDTO, error) {
	f, err := s.Get(ctx, ref)
	if err != nil {
		return nil, err
	}
	if err := s.Delete(ctx, f.ID, author); err != nil {
		return nil, err
	}
	return f, nil
}
