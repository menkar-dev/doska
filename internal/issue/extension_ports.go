package issue

import (
	"context"

	"github.com/menkar-dev/doska/internal/i18n"
)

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
	Checks  string // what the package registers, read at install; "" for older installs
}

type ExtensionFailure struct {
	Extension, At string
	Task          int64 // 0: the issue was not there
	Key           string
	Reason        i18n.M
}

// Value is JSON.
type ExtensionSetting struct{ Extension, Project, Key, Value string }

type ExtensionReads interface {
	ExtensionSettings(ctx context.Context) ([]ExtensionSetting, error)
	// By id.
	Extensions(ctx context.Context) ([]*ExtensionRow, error)
	// Newest first, without the packages.
	ExtensionVersions(ctx context.Context, id string) ([]ExtensionVersion, error)
	ExtensionVersion(ctx context.Context, seq int64) (*ExtensionVersion, error)
	// Newest first; id "" means every extension.
	ExtensionErrors(ctx context.Context, id string, limit int) ([]ExtensionFailure, error)
	ExtensionRev(ctx context.Context) (int64, error)
	// Drafts have no version in use; each says what its newest version does.
	ExtensionDrafts(ctx context.Context) ([]*ExtensionRow, error)
}

type ExtensionTx interface {
	TaskUnit
	// The first version creates the extension; the added one becomes current.
	AddExtensionVersion(ctx context.Context, v ExtensionVersion) (int64, error)
	// The version in use stays.
	SaveExtensionVersion(ctx context.Context, v ExtensionVersion) (int64, error)
	SetExtensionCurrent(ctx context.Context, id string, seq int64) error
	SetExtensionState(ctx context.Context, id, disabled string, fails int) error
	// Only if that version is still in use.
	CountExtensionErrors(ctx context.Context, id string, version int64, fails int) error
	// Turns off only what is still on with that version.
	TurnOffExtension(ctx context.Context, id string, version int64) (bool, error)
	RemoveExtension(ctx context.Context, id string) error
	SetExtensionUse(ctx context.Context, id, project string, on, strict bool) error
	// The value is JSON; "" removes it.
	SetExtensionSetting(ctx context.Context, id, project, key, value string) error
	AddExtensionError(ctx context.Context, f ExtensionFailure) error
	// Every global administrator.
	NotifyAdmins(ctx context.Context, task, entry int64) error
}

type ExtensionUnits interface {
	Write(ctx context.Context, fn func(ExtensionTx) error) error
}
