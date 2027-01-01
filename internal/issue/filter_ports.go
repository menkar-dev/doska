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

// A nil field means unchanged; both are required on create.
type FilterInput struct {
	Name   *string
	JQL    *string
	Author string
}

type FilterRepo interface {
	Filters(ctx context.Context) ([]*SavedFilter, error)
	Filter(ctx context.Context, id int64) (f *SavedFilter, found bool, err error)
	// By name only, never by number.
	FilterByName(ctx context.Context, name string) (f *SavedFilter, found bool, err error)
	FilterNames(ctx context.Context) ([]string, error)
	// Returns the query with statuses replaced by numbers.
	StoreJQL(ctx context.Context, jql string) (string, error)
	ShowJQL(ctx context.Context, jql string) string
}

type FilterTx interface {
	FilterRepo
	// A filter hidden from the writer is not found and not listed among the names.
	Visible() FilterRepo
	InsertFilter(ctx context.Context, name, jql, author string) (int64, error)
	SaveFilter(ctx context.Context, id int64, name, jql string) error
	RemoveFilter(ctx context.Context, id int64) error
}
