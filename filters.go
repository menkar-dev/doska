package main

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Сохранённые фильтры — именованные запросы JQL (jql.go). Правят и удаляют:
// владелец в интерфейсе — любой фильтр; по токену — только свой (тот же author) и
// никогда — фильтр владельца. Имена агентов под одним токеном не проверяются: это
// защита от ошибки, не от умысла.

type SavedFilter struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	JQL       string `json:"jql"`
	Author    string `json:"author"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type FilterInput struct {
	Name   *string `json:"name"`
	JQL    *string `json:"jql"`
	Author string  `json:"author"`
}

func checkFilterName(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", invalid("empty filter name")
	}
	if n := utf8.RuneCountInString(v); n > 80 {
		return "", invalid("filter name is %d characters: at most 80 allowed", n)
	}
	if _, err := strconv.ParseInt(strings.TrimPrefix(v, "#"), 10, 64); err == nil {
		return "", invalid("filter name %q is digits only: add a word", v)
	}
	return v, nil
}

func (s *Store) checkJQL(q querier, jql string) (string, error) {
	jql = strings.TrimSpace(jql)
	if jql == "" {
		return "", invalid("empty query")
	}
	if _, err := compileJQL(q, s.d, jql, s.now()); err != nil {
		return "", err
	}
	return jql, nil
}

func scanFilters(q querier, where string, args ...any) ([]*SavedFilter, error) {
	rows, err := q.Query(`SELECT id, name, jql, author, created_at, updated_at FROM saved_filters WHERE `+where+` ORDER BY name_key`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*SavedFilter{}
	for rows.Next() {
		var f SavedFilter
		if err := rows.Scan(&f.ID, &f.Name, &f.JQL, &f.Author, &f.CreatedAt, &f.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, &f)
	}
	return out, rows.Err()
}

func (s *Store) Filters(ctx context.Context) ([]*SavedFilter, error) {
	return scanFilters(s.db, "true")
}

// FilterByRef — фильтр по номеру или имени (без учёта регистра).
func (s *Store) FilterByRef(ctx context.Context, ref string) (*SavedFilter, error) {
	return filterByRef(s.db, ref)
}

func filterByRef(q querier, ref string) (*SavedFilter, error) {
	ref = strings.TrimSpace(ref)
	var fs []*SavedFilter
	var err error
	if n, perr := strconv.ParseInt(strings.TrimPrefix(ref, "#"), 10, 64); perr == nil {
		fs, err = scanFilters(q, "id = ?", n)
	} else {
		fs, err = scanFilters(q, "name_key = ?", strings.ToLower(ref))
	}
	if err != nil {
		return nil, err
	}
	if len(fs) == 0 {
		names, _ := stringList(q, `SELECT name FROM saved_filters ORDER BY name_key`)
		return nil, notFound("filter %q; existing: %s", ref, optStr(strings.Join(names, ", ")))
	}
	return fs[0], nil
}

// filterWritable — может ли author (по токену, если !anyAuthor) править фильтр f.
func filterWritable(f *SavedFilter, author string, anyAuthor bool) error {
	if anyAuthor {
		return nil
	}
	if normAssignee(f.Author) == owner {
		return fmt.Errorf("%w: filter \"%s\" belongs to the owner; it cannot be edited or deleted by token", ErrForbidden, f.Name)
	}
	if f.Author != authorOr(author) {
		return fmt.Errorf("%w: filter \"%s\" was created by %q — only they or the owner in the UI can edit it", ErrForbidden, f.Name, f.Author)
	}
	return nil
}

func (s *Store) CreateFilter(ctx context.Context, in FilterInput) (*SavedFilter, error) {
	if in.Name == nil || in.JQL == nil {
		return nil, invalid("name and jql are required")
	}
	name, err := checkFilterName(*in.Name)
	if err != nil {
		return nil, err
	}
	var id int64
	err = s.write(ctx, func(tx *sql.Tx) error {
		jql, err := s.checkJQL(tx, *in.JQL)
		if err != nil {
			return err
		}
		if f, _ := filterByRef(tx, name); f != nil {
			return fmt.Errorf("%w: filter \"%s\" already exists (#%d)", ErrConflict, f.Name, f.ID)
		}
		res, err := insertID(tx, `INSERT INTO saved_filters(name, name_key, jql, author, created_at, updated_at) VALUES (?,?,?,?,?,?)`,
			name, strings.ToLower(name), jql, authorOr(in.Author), s.stamp(), s.stamp())
		if err != nil {
			return err
		}
		id = res
		return s.audit(tx, in.Author, "filter:"+strconv.FormatInt(id, 10), fmt.Sprintf("Фильтр «%s» сохранён: %s", name, jql))
	})
	if err != nil {
		return nil, err
	}
	return s.FilterByRef(ctx, strconv.FormatInt(id, 10))
}

func (s *Store) UpdateFilter(ctx context.Context, id int64, in FilterInput, anyAuthor bool) (*SavedFilter, error) {
	err := s.write(ctx, func(tx *sql.Tx) error {
		f, err := filterByRef(tx, strconv.FormatInt(id, 10))
		if err != nil {
			return err
		}
		if err := filterWritable(f, in.Author, anyAuthor); err != nil {
			return err
		}
		var ch []string
		if in.Name != nil {
			name, err := checkFilterName(*in.Name)
			if err != nil {
				return err
			}
			if name != f.Name {
				if o, _ := filterByRef(tx, name); o != nil && o.ID != id {
					return fmt.Errorf("%w: filter \"%s\" already exists (#%d)", ErrConflict, o.Name, o.ID)
				}
				ch = append(ch, fmt.Sprintf("имя «%s» → «%s»", f.Name, name))
				f.Name = name
			}
		}
		if in.JQL != nil {
			jql, err := s.checkJQL(tx, *in.JQL)
			if err != nil {
				return err
			}
			if jql != f.JQL {
				ch = append(ch, "запрос: "+jql)
				f.JQL = jql
			}
		}
		if len(ch) == 0 {
			return nil
		}
		if _, err := tx.Exec(`UPDATE saved_filters SET name = ?, name_key = ?, jql = ?, updated_at = ? WHERE id = ?`, f.Name, strings.ToLower(f.Name), f.JQL, s.stamp(), id); err != nil {
			return err
		}
		return s.audit(tx, in.Author, "filter:"+strconv.FormatInt(id, 10), "Фильтр: "+strings.Join(ch, ", "))
	})
	if err != nil {
		return nil, err
	}
	return s.FilterByRef(ctx, strconv.FormatInt(id, 10))
}

func (s *Store) DeleteFilter(ctx context.Context, id int64, author string, anyAuthor bool) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		f, err := filterByRef(tx, strconv.FormatInt(id, 10))
		if err != nil {
			return err
		}
		if err := filterWritable(f, author, anyAuthor); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM saved_filters WHERE id = ?`, id); err != nil {
			return err
		}
		return s.audit(tx, author, "filter:"+strconv.FormatInt(id, 10), fmt.Sprintf("Фильтр «%s» удалён (был: %s)", f.Name, f.JQL))
	})
}

// SearchInput — поиск: запрос или сохранённый фильтр.
type SearchInput struct {
	JQL              string
	Filter           string // номер или имя сохранённого фильтра
	ArchivedProjects bool
	Limit            int
}

// SearchResult — найденное и сам выполненный запрос.
type SearchResult struct {
	JQL    string       `json:"jql"`
	Filter *SavedFilter `json:"filter,omitempty"`
	Tasks  []*Task      `json:"tasks"`
	Count  int          `json:"count"`  // сколько вернулось
	Points int          `json:"points"` // SP вернувшихся
	// Truncated — нашлось больше лимита; Total — сколько всего.
	Truncated bool `json:"truncated,omitempty"`
	Total     int  `json:"total"`
}

// searchMax — потолок выдачи поиска; больше — Truncated и Total.
const searchMax = 1000

// FilterByName — фильтр строго по имени (без учёта регистра), не по номеру:
// имя «12» — это имя, а не фильтр №12.
func (s *Store) FilterByName(ctx context.Context, name string) (*SavedFilter, error) {
	fs, err := scanFilters(s.db, "name_key = ?", strings.ToLower(strings.TrimSpace(name)))
	if err != nil {
		return nil, err
	}
	if len(fs) == 0 {
		return nil, notFound("filter %q", name)
	}
	return fs[0], nil
}

// Search выполняет запрос. Закрытые задачи не прячутся (запрос сам решает,
// нужны ли они); задачи проектов в архиве — только с ArchivedProjects или
// если запрос называет проект.
func (s *Store) Search(ctx context.Context, in SearchInput) (*SearchResult, error) {
	res := &SearchResult{JQL: strings.TrimSpace(in.JQL)}
	if strings.TrimSpace(in.Filter) != "" {
		f, err := s.FilterByRef(ctx, in.Filter)
		if err != nil {
			return nil, err
		}
		res.Filter, res.JQL = f, f.JQL
	}
	if res.JQL == "" {
		return nil, invalid("empty query: e.g. project = taskboard AND status != done ORDER BY priority")
	}
	if in.Limit <= 0 || in.Limit > searchMax {
		in.Limit = searchMax
	}
	f := Filter{JQL: res.JQL, IncludeArchived: true, ArchivedProject: in.ArchivedProjects, Limit: in.Limit + 1}
	ts, err := s.List(ctx, f)
	if err != nil {
		return nil, err
	}
	res.Total = len(ts)
	if len(ts) > in.Limit {
		// Обрезано: молча — нельзя, отдаём и честный итог.
		ts, res.Truncated = ts[:in.Limit], true
		f.Limit, f.CountInto = 0, &res.Total
		if _, err := s.List(ctx, f); err != nil {
			return nil, err
		}
	}
	res.Tasks, res.Count = ts, len(ts)
	for _, t := range ts {
		if t.Points != nil {
			res.Points += *t.Points
		}
	}
	return res, nil
}

// FilterCounts — сколько задач находит каждый сохранённый фильтр (DOSKA-69):
// счётчики боковой панели списка. Считает сервер, один вызов на страницу, а не
// по запросу из браузера на фильтр. Фильтр, который не выполнился (процесс
// поменяли, поле исчезло), в карте отсутствует — панель покажет его без числа,
// а не уронит страницу. Закрытые задачи считаются: так же, как в самом поиске.
func (s *Store) FilterCounts(ctx context.Context, fs []*SavedFilter, archivedProjects bool) map[int64]int {
	out := make(map[int64]int, len(fs))
	for _, f := range fs {
		var n int
		if _, err := s.List(ctx, Filter{JQL: f.JQL, IncludeArchived: true, ArchivedProject: archivedProjects, CountInto: &n}); err == nil {
			out[f.ID] = n
		}
	}
	return out
}
