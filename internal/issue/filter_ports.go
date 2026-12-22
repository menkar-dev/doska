package issue

import "context"

// SavedFilter — сохранённый фильтр: именованный запрос JQL. Модель домена, JSON-тегов нет: форма наружу — DTO сервиса.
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

// FilterRepo — порт хранения фильтров: запросы и сборка модели, без правил.
type FilterRepo interface {
	// Filters — все фильтры по имени без учёта регистра.
	Filters(ctx context.Context) ([]*SavedFilter, error)
	// Filter — фильтр по номеру; found == false — такого нет.
	Filter(ctx context.Context, id int64) (f *SavedFilter, found bool, err error)
	// FilterByName — фильтр по имени без учёта регистра, строго по имени, не по номеру.
	FilterByName(ctx context.Context, name string) (f *SavedFilter, found bool, err error)
	// FilterNames — имена всех фильтров: подсказка в отказе «нет такого».
	FilterNames(ctx context.Context) ([]string, error)
	// StoreJQL — запрос разбирается и собирается в SQL (иначе отказ с разбором); статусы в нём переписаны номерами.
	StoreJQL(ctx context.Context, jql string) (string, error)
	// ShowJQL — запрос как его читает человек: номера статусов заменены их текущими ключами.
	ShowJQL(ctx context.Context, jql string) string
}

// FilterTx — репозиторий над единицей работы: чтения в ней видят её записи.
type FilterTx interface {
	FilterRepo
	// Visible — те же чтения глазами пишущего: скрытый от него фильтр не найден и в списке имён не назван.
	Visible() FilterRepo
	InsertFilter(ctx context.Context, name, jql, author string) (int64, error)
	SaveFilter(ctx context.Context, id int64, name, jql string) error
	RemoveFilter(ctx context.Context, id int64) error
}
