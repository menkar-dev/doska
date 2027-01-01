package issue

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// The store behind AdminTx only reads and writes rows. Task events go through Sink, settings through Audit.

// Only an administrator manages settings; saved filters are the exception (filter_write.go).
type AdminRepo interface {
	RequireAdmin(ctx context.Context) error
	Reads() AdminReads
	Write(ctx context.Context, fn func(AdminTx) error) error
}

type AdminReads interface {
	ProjectReader
	Today() string
	Stamp() string
}

type AdminTx interface {
	AdminReads
	Sink
	WorkflowTx() WorkflowTx
	VersionTx() VersionTx
	VersionTaskOps
	FilterTx() FilterTx
	QuickTx() QuickTx
	GitTx() GitTx
	ProjectTx() ProjectTx
	ProjectTaskOps
	DemoTx() DemoTx
	ImportTx() ImportTx
	MoveOps
	// Only tests make it fail.
	Step(name string) error
	LabelTx() LabelTx
	FieldTx() FieldTx
	TypeTx() TypeTx
	LabelTaskOps
	Audit(ctx context.Context, author, subject string, e i18n.M) error
}

// An empty key counts as an unknown project.
func CheckProjectWritable(ctx context.Context, q ProjectReader, key string) error {
	archived, found, err := q.ProjectState(ctx, key)
	if err != nil {
		return err
	}
	if !found {
		keys, err := q.OpenProjectKeys(ctx)
		if err != nil {
			return err
		}
		keys = slices.DeleteFunc(keys, func(k string) bool { return !CanSee(ctx, k) })
		return i18n.Invalid("err.project.unknown", key, strings.Join(keys, ", "))
	}
	if archived {
		return i18n.Invalid("err.project.archived", key)
	}
	return nil
}

var (
	reProjectKey = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,59}$`)
	reStatusKey  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	reColor      = regexp.MustCompile(`^#[0-9a-f]{6}$`)
)

// An empty colour is allowed.
func NormColor(c string) (string, error) {
	c = strings.ToLower(strings.TrimSpace(c))
	if c != "" && !reColor.MatchString(c) {
		return "", i18n.Invalid("err.project.color", c)
	}
	return c, nil
}

// max is in runes.
func CheckName(what i18n.Texter, v string, max int) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", i18n.Invalid("err.wf.empty_name", what)
	}
	if n := len([]rune(v)); n > max {
		return "", i18n.Invalid("err.wf.name_long", what, n, max)
	}
	return v, nil
}
