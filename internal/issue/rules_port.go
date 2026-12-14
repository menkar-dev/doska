package issue

import "context"

import "github.com/menkar-dev/doska/internal/i18n"

// RuleReads — чтения единицы работы, на которых решают правила записи задачи.
type RuleReads interface {
	ProjectReader
	Versions() VersionReader
	RefReads
	SprintRefReads
	LabelReads
	LabelWrites
	Audit(ctx context.Context, author, subject string, e i18n.M) error
}

// Rules — правила записи задачи над чтениями единицы работы: можно ли писать в проект, какая версия, спринт,
// задача и метки имеются в виду. Хранилище встраивает Rules в свою единицу работы и больше ничего не решает.
type Rules struct{ R RuleReads }

func (r Rules) ProjectWritable(ctx context.Context, project string) error {
	return CheckProjectWritable(ctx, r.R, project)
}

func (r Rules) ResolveVersion(ctx context.Context, project, ref string) (*int64, error) {
	return ResolveVersion(ctx, r.R.Versions(), project, ref)
}

func (r Rules) OpenVersion(ctx context.Context, id *int64) error {
	return OpenVersion(ctx, r.R.Versions(), id)
}

func (r Rules) ResolveSprint(ctx context.Context, ref string) (*int64, error) {
	return ResolveSprint(ctx, r.R, ref)
}

func (r Rules) ResolveRef(ctx context.Context, ref string) (int64, error) {
	return ResolveRef(ctx, r.R, ref)
}

func (r Rules) EnsureLabels(ctx context.Context, tags []string, create bool, author string) error {
	return EnsureLabels(ctx, r.R, tags, create, author)
}
