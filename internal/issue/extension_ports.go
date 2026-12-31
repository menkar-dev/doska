package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

// why an extension is off for the whole board
const (
	ExtOff       = "admin"
	ExtTurnedOff = "errors"
)

type ExtensionRow struct {
	ID, Name, Version, Author, Description string
	Current                                int64 // seq of the version in use
	Disabled                               string
	Fails                                  int
	Uses                                   []ExtensionUse
}

// ExtensionUse is a project a rule is on in.
type ExtensionUse struct {
	Project, Name, Color string
	Strict               bool
}

type ExtensionVersion struct {
	Seq                      int64
	Extension, Version, Name string
	Author, Description      string
	InstalledAt, InstalledBy string
	// only where one version is read
	Package []byte
	Checks  string // what the package registers, read at installing; "" for what was installed before that
}

type ExtensionFailure struct {
	Extension, At string
	Task          int64 // 0: the issue was not there
	Key           string
	Reason        i18n.M
}

// ExtensionSetting is a value a project filled in; Value is JSON.
type ExtensionSetting struct{ Extension, Project, Key, Value string }

type ExtensionReads interface {
	// ExtensionSettings of every extension and project.
	ExtensionSettings(ctx context.Context) ([]ExtensionSetting, error)
	// Extensions with the projects they are on in, by id.
	Extensions(ctx context.Context) ([]*ExtensionRow, error)
	// ExtensionVersions of one, newest first, without the packages.
	ExtensionVersions(ctx context.Context, id string) ([]ExtensionVersion, error)
	ExtensionVersion(ctx context.Context, seq int64) (*ExtensionVersion, error)
	// ExtensionErrors, newest first; id "" for every extension.
	ExtensionErrors(ctx context.Context, id string, limit int) ([]ExtensionFailure, error)
	ExtensionRev(ctx context.Context) (int64, error)
	// ExtensionDrafts have no version in use; each says what its newest version does.
	ExtensionDrafts(ctx context.Context) ([]*ExtensionRow, error)
}

type ExtensionTx interface {
	TaskUnit
	// AddExtensionVersion creates the extension on its first version and makes the version the current one.
	AddExtensionVersion(ctx context.Context, v ExtensionVersion) (int64, error)
	// SaveExtensionVersion adds a version and leaves the one in use.
	SaveExtensionVersion(ctx context.Context, v ExtensionVersion) (int64, error)
	SetExtensionCurrent(ctx context.Context, id string, seq int64) error
	// SetExtensionState writes why it is off and the errors in a row.
	SetExtensionState(ctx context.Context, id, disabled string, fails int) error
	// CountExtensionErrors writes the errors in a row of the version that is still in use.
	CountExtensionErrors(ctx context.Context, id string, version int64, fails int) error
	// TurnOffExtension turns off for errors what is still on with that version, and reports whether it did.
	TurnOffExtension(ctx context.Context, id string, version int64) (bool, error)
	RemoveExtension(ctx context.Context, id string) error
	SetExtensionUse(ctx context.Context, id, project string, on, strict bool) error
	// SetExtensionSetting stores the JSON of a value; "" removes it.
	SetExtensionSetting(ctx context.Context, id, project, key, value string) error
	AddExtensionError(ctx context.Context, f ExtensionFailure) error
	// NotifyAdmins puts an entry into the inbox of every global administrator.
	NotifyAdmins(ctx context.Context, task, entry int64) error
}

type ExtensionUnits interface {
	Write(ctx context.Context, fn func(ExtensionTx) error) error
}
