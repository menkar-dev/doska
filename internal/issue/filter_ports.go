package issue

import "context"

type SavedFilter struct {
	ID        int64
	Name      string
	JQL       string
	Author    string
	CreatedAt string
	UpdatedAt string
}

// FilterInput — вход записи фильтра; nil-поле — «не менять» (при создании оба обязательны).
type FilterInput struct {
	Name   *string
	JQL    *string
	Author string
}

type FilterRepo interface {
	Filters(ctx context.Context) ([]*SavedFilter, error)
	Filter(ctx context.Context, id int64) (f *SavedFilter, found bool, err error)
	// FilterByName — фильтр по имени без учёта регистра, строго по имени, не по номеру.
	FilterByName(ctx context.Context, name string) (f *SavedFilter, found bool, err error)
	FilterNames(ctx context.Context) ([]string, error)
	// StoreJQL — запрос разбирается и собирается в SQL (иначе отказ с разбором); статусы в нём переписаны номерами.
	StoreJQL(ctx context.Context, jql string) (string, error)
	// ShowJQL — запрос как его читает человек: номера статусов заменены их текущими ключами.
	ShowJQL(ctx context.Context, jql string) string
}

type FilterTx interface {
	FilterRepo
	// Visible — те же чтения глазами пишущего: скрытый от него фильтр не найден и в списке имён не назван.
	Visible() FilterRepo
	InsertFilter(ctx context.Context, name, jql, author string) (int64, error)
	SaveFilter(ctx context.Context, id int64, name, jql string) error
	RemoveFilter(ctx context.Context, id int64) error
}
