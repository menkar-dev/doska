package issue

import "context"

type VersionReader interface {
	VersionByNumber(ctx context.Context, id int64) (project string, found bool, err error)
	VersionByName(ctx context.Context, project, name string) (id int64, found bool, err error)
	// In release order.
	OpenVersionNames(ctx context.Context, project string) ([]string, error)
	// sql.ErrNoRows if there is none
	VersionHead(ctx context.Context, id int64) (name, status string, err error)
}

type VersionRepo interface {
	VersionReader
	// found is false if there is none.
	Version(ctx context.Context, id int64) (v *Version, found bool, err error)
	// released includes released ones.
	Versions(ctx context.Context, project string, released bool) ([]*Version, error)
	// Other than except, in release order.
	UnreleasedVersions(ctx context.Context, project string, except int64) ([]*Version, error)
	VersionNameTaken(ctx context.Context, project, name string, except int64) (bool, error)
	// openOnly: unclosed only.
	VersionTasks(ctx context.Context, id int64, openOnly bool) ([]Ref, error)
}

type VersionTx interface {
	VersionRepo
	InsertVersion(ctx context.Context, project, name, description, start, release string) (int64, error)
	SaveVersion(ctx context.Context, id int64, name, description, start, release string) error
	MarkReleased(ctx context.Context, id int64, releaseDate string) error
	MarkUnreleased(ctx context.Context, id int64) error
	RemoveVersion(ctx context.Context, id int64) error
}

type VersionTaskOps interface {
	// nil clears it; moves updated_at.
	SetTaskVersion(ctx context.Context, task int64, to *int64) error
	ClearVersion(ctx context.Context, id int64) error
}
