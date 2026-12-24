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
// не проверяются: это защита от ошибки, не от умысла. Сами права сценарии не проверяют: anyAuthor приходит параметром.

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

// checkJQL — запрос как набран (для журнала) и как он хранится (статусы номерами).
func checkJQL(ctx context.Context, q FilterRepo, jql string) (typed, stored string, err error) {
	typed = strings.TrimSpace(jql)
	if typed == "" {
		return "", "", i18n.Invalid("err.filter.empty_query")
	}
	if stored, err = q.StoreJQL(ctx, typed); err != nil {
		return "", "", err
	}
	return typed, stored, nil
}

// editedFilter — фильтр, каким он хранится; скрытый от пишущего отвечает как несуществующий.
func editedFilter(ctx context.Context, ft FilterTx, id int64) (*SavedFilter, error) {
	ref := strconv.FormatInt(id, 10)
	if _, err := LoadFilter(ctx, ft.Visible(), ref); err != nil {
		return nil, err
	}
	return LoadFilter(ctx, ft, ref)
}

// nameTaken — отказ занятого имени: видимый пишущему фильтр называется, скрытый — нет ни имени, ни номера, ни автора.
func nameTaken(ctx context.Context, ft FilterTx, taken *SavedFilter) error {
	_, found, err := ft.Visible().FilterByName(ctx, taken.Name)
	switch {
	case err != nil:
		return err
	case found:
		return i18n.Conflict("err.filter.exists", taken.Name, taken.ID)
	}
	return i18n.Conflict("err.filter.name_taken")
}

// FilterWritable — может ли author (по токену, если !anyAuthor) править фильтр f.
func FilterWritable(f *SavedFilter, author string, anyAuthor bool) error {
	if anyAuthor {
		return nil
	}
	if NormAssignee(f.Author) == Owner() {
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
		ft := tx.FilterTx()
		typed, jql, err := checkJQL(ctx, ft, *in.JQL)
		if err != nil {
			return err
		}
		f, found, err := ft.FilterByName(ctx, name)
		if err != nil {
			return err
		}
		if found {
			return nameTaken(ctx, ft, f)
		}
		if id, err = ft.InsertFilter(ctx, name, jql, AuthorOr(in.Author)); err != nil {
			return err
		}
		return tx.Audit(ctx, in.Author, FilterSubject(id), Ev("au.filter_saved", name, typed))
	})
	return id, err
}

// UpdateFilter правит имя и запрос; anyAuthor — вправе ли правящий трогать чужой фильтр.
func UpdateFilter(ctx context.Context, r AdminRepo, id int64, in FilterInput, anyAuthor bool) error {
	return r.Write(ctx, func(tx AdminTx) error {
		ft := tx.FilterTx()
		f, err := editedFilter(ctx, ft, id)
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
				o, found, err := ft.FilterByName(ctx, name)
				if err != nil {
					return err
				}
				if found && o.ID != id {
					return nameTaken(ctx, ft, o)
				}
				ch = append(ch, Ev("ev.name_change", f.Name, name))
				f.Name = name
			}
		}
		if in.JQL != nil {
			typed, jql, err := checkJQL(ctx, ft, *in.JQL)
			if err != nil {
				return err
			}
			if jql != f.JQL {
				ch = append(ch, Ev("au.filter_query", typed))
				f.JQL = jql
			}
		}
		if len(ch) == 0 {
			return nil
		}
		if err := ft.SaveFilter(ctx, id, f.Name, f.JQL); err != nil {
			return err
		}
		return tx.Audit(ctx, in.Author, FilterSubject(id), Ev("au.filter_changed", Join(ch...)))
	})
}

// DeleteFilter удаляет фильтр.
func DeleteFilter(ctx context.Context, r AdminRepo, id int64, author string, anyAuthor bool) error {
	return r.Write(ctx, func(tx AdminTx) error {
		ft := tx.FilterTx()
		f, err := editedFilter(ctx, ft, id)
		if err != nil {
			return err
		}
		if err := FilterWritable(f, author, anyAuthor); err != nil {
			return err
		}
		if err := ft.RemoveFilter(ctx, id); err != nil {
			return err
		}
		return tx.Audit(ctx, author, FilterSubject(id), Ev("au.filter_deleted", f.Name, ft.ShowJQL(ctx, f.JQL)))
	})
}
