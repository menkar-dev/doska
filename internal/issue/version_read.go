package issue

import (
	"context"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Правила чтения версий: отказ «нет такой», видимость, поиск по номеру или имени, куда уносить хвост.

// LoadVersion — версия с прогрессом; нет такой — NotFound.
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

// LoadVisibleVersion — версия, проект которой читающий видит; чужой проект — как будто версии нет.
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

// ProjectVersions — версии проекта в порядке выпуска; released — и выпущенные. Нет проекта или он невидим — NotFound.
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

// ResolveVersion — версия проекта по номеру или имени. "", "0", "none" — без версии.
func ResolveVersion(ctx context.Context, q VersionReader, project, ref string) (*int64, error) {
	ref = strings.TrimSpace(ref)
	switch strings.ToLower(ref) {
	case "", "0", "none", "-":
		return nil, nil
	}
	if project == "" {
		return nil, i18n.Invalid("err.version.no_project")
	}
	// невидимый проект — как несуществующий: иначе отказ перечислил бы его версии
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
		// версия невидимого проекта — как несуществующая: отказ назвал бы её проект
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

// OpenVersion — в выпущенную версию задачи не добавляют: её состав — история выпуска. Проверяется на
// каждом пути, где версия задаче ставится.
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

// VersionRef — номер версии по номеру или по имени в проекте (для MCP). visible проверяет, что номер виден читающему.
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

// NextVersion — ближайшая невыпущенная версия после v из open (в порядке версий); nil — других нет.
func NextVersion(open []*Version, v *Version) *Version {
	if len(open) == 0 {
		return nil
	}
	// Позже по порядку, иначе — первая из оставшихся.
	for _, x := range open {
		if v.ReleaseDate == "" || x.ReleaseDate == "" || x.ReleaseDate >= v.ReleaseDate {
			return x
		}
	}
	return open[0]
}

// ReleaseTargets — куда можно унести хвост невыпущенной версии v: сначала ближайшая невыпущенная, потом
// остальные из open; у выпущенной — никуда.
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
