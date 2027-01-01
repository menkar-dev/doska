package issue

import (
	"context"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

func LoadVersion(ctx context.Context, r VersionRepo, id int64) (*Version, error) {
	v, found, err := r.Version(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, i18n.NotFound("err.nf.version_id", id)
	}
	return v, nil
}

// A version of another project looks absent.
func LoadVisibleVersion(ctx context.Context, r VersionRepo, canSee func(project string) bool, id int64) (*Version, error) {
	v, err := LoadVersion(ctx, r, id)
	if err != nil {
		return nil, err
	}
	if !canSee(v.Project) {
		return nil, i18n.NotFound("err.nf.version_id", id)
	}
	return v, nil
}

// A hidden project is NotFound.
func ProjectVersions(ctx context.Context, p ProjectReader, r VersionRepo, canSee func(project string) bool, project string, released bool) ([]*Version, error) {
	_, found, err := p.ProjectState(ctx, project)
	if err != nil {
		return nil, err
	}
	if !found || !canSee(project) {
		return nil, i18n.NotFound("err.nf.project", project)
	}
	return r.Versions(ctx, project, released)
}

// "", "0" and "none" mean no version.
func ResolveVersion(ctx context.Context, q VersionReader, project, ref string) (*int64, error) {
	ref = strings.TrimSpace(ref)
	switch strings.ToLower(ref) {
	case "", "0", "none", "-":
		return nil, nil
	}
	if project == "" {
		return nil, i18n.Invalid("err.version.no_project")
	}
	// otherwise the refusal would list the versions of a hidden project
	if !CanSee(ctx, project) {
		return nil, i18n.NotFound("err.nf.project", project)
	}
	var id int64
	var vp string
	var found bool
	var err error
	if n, perr := strconv.ParseInt(strings.TrimPrefix(ref, "#"), 10, 64); perr == nil {
		id = n
		vp, found, err = q.VersionByNumber(ctx, n)
		// the refusal would name the project of a hidden version
		found = found && CanSee(ctx, vp)
	} else {
		vp = project
		id, found, err = q.VersionByName(ctx, project, ref)
	}
	if err == nil && !found {
		names, _ := q.OpenVersionNames(ctx, project)
		return nil, i18n.Invalid("err.version.not_found_list",
			ref, project, OptStr(strings.Join(names, ", ")), project)
	}
	if err != nil {
		return nil, err
	}
	if vp != project {
		return nil, i18n.Invalid("err.version.wrong_project", id, vp, project)
	}
	return &id, nil
}

// A released version's issues are release history. Checked on every path that sets a version.
func OpenVersion(ctx context.Context, q VersionReader, id *int64) error {
	if id == nil {
		return nil
	}
	name, status, err := q.VersionHead(ctx, *id)
	if err != nil {
		return err
	}
	if status == "released" {
		return i18n.Invalid("err.version.released_add", name)
	}
	return nil
}

// visible tells whether the reader sees the number.
func VersionRef(ctx context.Context, q VersionReader, visible func(id int64) error, project, ref string) (int64, error) {
	if _, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(ref), "#"), 10, 64); err != nil && project == "" {
		return 0, i18n.Invalid("err.version.need_project_for_name", ref)
	}
	if project == "" {
		n, _ := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(ref), "#"), 10, 64)
		if err := visible(n); err != nil {
			return 0, err
		}
		return n, nil
	}
	id, err := ResolveVersion(ctx, q, project, ref)
	if err != nil {
		return 0, err
	}
	if id == nil {
		return 0, i18n.Invalid("err.version.specify")
	}
	return *id, nil
}

// nil if there are no others.
func NextVersion(open []*Version, v *Version) *Version {
	if len(open) == 0 {
		return nil
	}
	for _, x := range open {
		if v.ReleaseDate == "" || x.ReleaseDate == "" || x.ReleaseDate >= v.ReleaseDate {
			return x
		}
	}
	return open[0]
}

// A released version has none.
func ReleaseTargets(open []*Version, v *Version) []*Version {
	out := []*Version{}
	if v.Status != "unreleased" {
		return out
	}
	next := NextVersion(open, v)
	if next != nil {
		out = append(out, next)
	}
	for _, o := range open {
		if next == nil || o.ID != next.ID {
			out = append(out, o)
		}
	}
	return out
}
