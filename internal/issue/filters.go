package issue

import (
	"context"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Сохранённые фильтры — именованные запросы JQL. Правят и удаляют: владелец в интерфейсе — любой фильтр;
// по токену — только свой (тот же author) и никогда — фильтр владельца. Имена агентов под одним токеном
// не проверяются: это защита от ошибки, не от умысла.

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

// FilterReads — чтения сценариев фильтров.
type FilterReads interface {
	// FilterByRef — фильтр по номеру или имени (без учёта регистра); нет такого — NotFound.
	FilterByRef(ctx context.Context, ref string) (*SavedFilter, error)
	// ValidateJQL — запрос разбирается и собирается в SQL; иначе отказ с разбором.
	ValidateJQL(ctx context.Context, jql string) error
}

// FilterWrites — записи сценариев фильтров.
type FilterWrites interface {
	InsertFilter(ctx context.Context, name, jql, author string) (int64, error)
	SaveFilter(ctx context.Context, id int64, name, jql string) error
	RemoveFilter(ctx context.Context, id int64) error
}

// FilterSubject — адресат записи журнала настроек о фильтре.
func FilterSubject(id int64) string { return "filter:" + strconv.FormatInt(id, 10) }

func CheckFilterName(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", i18n.Invalid("err.filter.empty_name")
	}
	if n := utf8.RuneCountInString(v); n > 80 {
		return "", i18n.Invalid("err.filter.name_long", n)
	}
	if _, err := strconv.ParseInt(strings.TrimPrefix(v, "#"), 10, 64); err == nil {
		return "", i18n.Invalid("err.filter.name_digits", v)
	}
	return v, nil
}

func checkJQL(ctx context.Context, q FilterReads, jql string) (string, error) {
	jql = strings.TrimSpace(jql)
	if jql == "" {
		return "", i18n.Invalid("err.filter.empty_query")
	}
	if err := q.ValidateJQL(ctx, jql); err != nil {
		return "", err
	}
	return jql, nil
}

// FilterWritable — может ли author (по токену, если !anyAuthor) править фильтр f.
func FilterWritable(f *SavedFilter, author string, anyAuthor bool) error {
	if anyAuthor {
		return nil
	}
	if NormAssignee(f.Author) == Owner {
		return i18n.Forbidden("err.filter.owner_token", f.Name)
	}
	if f.Author != AuthorOr(author) {
		return i18n.Forbidden("err.filter.edit_other", f.Name, f.Author)
	}
	return nil
}

// CreateFilter сохраняет запрос под именем; номер фильтра перечитывает вызывающий.
func CreateFilter(ctx context.Context, r AdminRepo, in FilterInput) (int64, error) {
	if in.Name == nil || in.JQL == nil {
		return 0, i18n.Invalid("err.filter.need_name_jql")
	}
	name, err := CheckFilterName(*in.Name)
	if err != nil {
		return 0, err
	}
	var id int64
	err = r.Write(ctx, func(tx AdminTx) error {
		jql, err := checkJQL(ctx, tx, *in.JQL)
		if err != nil {
			return err
		}
		if f, _ := tx.FilterByRef(ctx, name); f != nil {
			return i18n.Conflict("err.filter.exists", f.Name, f.ID)
		}
		if id, err = tx.InsertFilter(ctx, name, jql, AuthorOr(in.Author)); err != nil {
			return err
		}
		return tx.Audit(ctx, in.Author, FilterSubject(id), Ev("au.filter_saved", name, jql))
	})
	return id, err
}

// UpdateFilter правит имя и запрос; anyAuthor — вправе ли правящий трогать чужой фильтр.
func UpdateFilter(ctx context.Context, r AdminRepo, id int64, in FilterInput, anyAuthor bool) error {
	return r.Write(ctx, func(tx AdminTx) error {
		f, err := tx.FilterByRef(ctx, strconv.FormatInt(id, 10))
		if err != nil {
			return err
		}
		if err := FilterWritable(f, in.Author, anyAuthor); err != nil {
			return err
		}
		var ch []i18n.M
		if in.Name != nil {
			name, err := CheckFilterName(*in.Name)
			if err != nil {
				return err
			}
			if name != f.Name {
				if o, _ := tx.FilterByRef(ctx, name); o != nil && o.ID != id {
					return i18n.Conflict("err.filter.exists", o.Name, o.ID)
				}
				ch = append(ch, Ev("ev.name_change", f.Name, name))
				f.Name = name
			}
		}
		if in.JQL != nil {
			jql, err := checkJQL(ctx, tx, *in.JQL)
			if err != nil {
				return err
			}
			if jql != f.JQL {
				ch = append(ch, Ev("au.filter_query", jql))
				f.JQL = jql
			}
		}
		if len(ch) == 0 {
			return nil
		}
		if err := tx.SaveFilter(ctx, id, f.Name, f.JQL); err != nil {
			return err
		}
		return tx.Audit(ctx, in.Author, FilterSubject(id), Ev("au.filter_changed", Join(ch...)))
	})
}

// DeleteFilter удаляет фильтр.
func DeleteFilter(ctx context.Context, r AdminRepo, id int64, author string, anyAuthor bool) error {
	return r.Write(ctx, func(tx AdminTx) error {
		f, err := tx.FilterByRef(ctx, strconv.FormatInt(id, 10))
		if err != nil {
			return err
		}
		if err := FilterWritable(f, author, anyAuthor); err != nil {
			return err
		}
		if err := tx.RemoveFilter(ctx, id); err != nil {
			return err
		}
		return tx.Audit(ctx, author, FilterSubject(id), Ev("au.filter_deleted", f.Name, f.JQL))
	})
}
